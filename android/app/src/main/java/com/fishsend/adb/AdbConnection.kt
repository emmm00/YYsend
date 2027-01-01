// Adapted from scrcpy-android (https://github.com/feggaa/scrcpy-android), MIT License,
// Copyright (c) 2026 Laid Feggaa (Rabi3). Modified for YYsend (USB-only, blocking connect,
// negotiated ADB stream payload size).
package com.fishsend.adb

import android.content.Context
import android.hardware.usb.UsbDevice
import android.hardware.usb.UsbManager
import android.util.Log
import java.io.IOException
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/** Minimal ADB host connection over USB (CNXN / AUTH / stream multiplexing). */
class AdbConnection private constructor(
    private val transport: AdbTransport,
    private val privKey: java.security.PrivateKey,
    private val pubKey: ByteArray,
) {
    companion object {
        private const val TAG = "YYsendAdb"

        /** Blocking connect: caller must run on a background thread. */
        fun connectUsb(context: Context, device: UsbDevice, usbManager: UsbManager): AdbConnection {
            val (priv, pub) = AdbAuthHelper.getOrCreateKeys(context)
            val usbTransport = UsbAdbTransport.open(device, usbManager)
            val conn = AdbConnection(usbTransport, priv, pub)
            try {
                conn.sendCnxn()
                conn.startReader()
                conn.waitConnected()
                return conn
            } catch (e: Exception) {
                runCatching { conn.close() }
                throw e
            }
        }
    }

    private val localIdGen = AtomicInteger(1)
    private val streams = ConcurrentHashMap<Int, AdbStream>()
    private val alive = AtomicBoolean(true)
    private val writeLock = Any()
    private val connectedLatch = CountDownLatch(1)
    private val signatureSent = AtomicBoolean(false)
    private val pubKeySent = AtomicBoolean(false)
    private lateinit var readerThread: Thread

    val isConnected: Boolean get() = connectedLatch.count == 0L

    private fun startReader() {
        readerThread = Thread(::readLoop, "yy-adb-reader").also {
            it.isDaemon = true
            it.start()
        }
    }

    private fun sendCnxn() {
        val banner = "host::features=shell_v2,stat_v2,ls_v2,apex,abb,fixed_push_symlink_timestamp"
        send(AdbProtocol.A_CNXN, AdbProtocol.A_VERSION, AdbProtocol.ADB_MAX_DATA, banner.toByteArray())
    }

    private fun waitConnected() {
        if (!connectedLatch.await(60, TimeUnit.SECONDS)) {
            throw IOException("ADB 授权超时：请在对方手机点「允许 USB 调试」后重试")
        }
    }

    private fun readLoop() {
        try {
            while (alive.get()) {
                val msg = readMsg() ?: break
                dispatch(msg)
            }
        } catch (e: Exception) {
            if (alive.get()) Log.e(TAG, "ADB read error", e)
        } finally {
            alive.set(false)
            streams.values.forEach { it.onClose() }
            streams.clear()
        }
    }

    private fun readMsg(): AdbProtocol.Msg? {
        val hdr = transport.read(24) ?: return null
        if (hdr.size < 24) return null
        val buf = ByteBuffer.wrap(hdr).order(ByteOrder.LITTLE_ENDIAN)
        val cmd = buf.int; val a0 = buf.int; val a1 = buf.int
        val len = buf.int; buf.int; buf.int
        if (len < 0 || len > (8 shl 20)) return null
        val data = if (len > 0) (transport.read(len) ?: return null) else ByteArray(0)
        return AdbProtocol.Msg(cmd, a0, a1, data)
    }

    private fun dispatch(msg: AdbProtocol.Msg) {
        when (msg.cmd) {
            AdbProtocol.A_CNXN -> {
                // CNXN: arg0=version, arg1=maxdata
                val peerMax = msg.arg1
                AdbStream.maxPayload = minOf(256 * 1024, maxOf(4096, peerMax))
                Log.i(TAG, "ADB connected, peer maxdata=$peerMax, payload=${AdbStream.maxPayload}")
                connectedLatch.countDown()
            }
            AdbProtocol.A_AUTH -> when (msg.arg0) {
                AdbProtocol.ADB_AUTH_TOKEN -> {
                    if (!signatureSent.getAndSet(true)) {
                        val sig = AdbAuthHelper.sign(privKey, msg.data)
                        send(AdbProtocol.A_AUTH, AdbProtocol.ADB_AUTH_SIGNATURE, 0, sig)
                    } else if (!pubKeySent.getAndSet(true)) {
                        Log.i(TAG, "Sending ADB public key — please tap Allow on the device")
                        send(AdbProtocol.A_AUTH, AdbProtocol.ADB_AUTH_RSAPUBLICKEY, 0, pubKey)
                    }
                }
                else -> {
                    if (!pubKeySent.getAndSet(true)) {
                        send(AdbProtocol.A_AUTH, AdbProtocol.ADB_AUTH_RSAPUBLICKEY, 0, pubKey)
                    }
                }
            }
            AdbProtocol.A_OKAY -> {
                val stream = streams[msg.arg1]
                if (stream == null) {
                    send(AdbProtocol.A_CLSE, msg.arg1, msg.arg0)
                    return
                }
                stream.remoteId = msg.arg0
                stream.onOkay()
            }
            AdbProtocol.A_WRTE -> {
                val stream = streams[msg.arg1] ?: return
                stream.onData(msg.data)
            }
            AdbProtocol.A_CLSE -> streams.remove(msg.arg1)?.onClose()
            else -> Log.w(TAG, "Unknown ADB cmd 0x${msg.cmd.toString(16)}")
        }
    }

    /** Open a service stream, e.g. "tcp:42990" (adbd connects to its own localhost:42990). */
    fun open(service: String): AdbStream {
        if (!alive.get()) throw IOException("ADB connection is closed")
        val localId = localIdGen.getAndIncrement()
        val stream = AdbStream(localId)
        stream.writeToDevice = { data -> send(AdbProtocol.A_WRTE, localId, stream.remoteId, data) }
        stream.sendOkay = { send(AdbProtocol.A_OKAY, localId, stream.remoteId) }
        stream.onCloseCallback = {
            if (streams.remove(localId, stream)) {
                send(AdbProtocol.A_CLSE, localId, stream.remoteId)
            }
        }
        streams[localId] = stream
        try {
            if (stream.isClosed()) throw IOException("ADB stream open cancelled")
            send(AdbProtocol.A_OPEN, localId, 0, (service + "\u0000").toByteArray())
            stream.waitReady(10_000)
            return stream
        } catch (e: Exception) {
            val registered = streams.remove(localId, stream)
            runCatching { stream.close() }
            if (registered) runCatching { send(AdbProtocol.A_CLSE, localId, stream.remoteId) }
            throw e
        }
    }

    fun close() {
        alive.set(false)
        transport.shutdown()
        try { readerThread.join(2000) } catch (_: InterruptedException) {}
        transport.close()
    }

    private fun send(cmd: Int, arg0: Int, arg1: Int, data: ByteArray = ByteArray(0)) {
        try {
            val sum = data.fold(0) { acc, b -> acc + (b.toInt() and 0xFF) }
            val hdr = ByteBuffer.allocate(24).order(ByteOrder.LITTLE_ENDIAN).also {
                it.putInt(cmd); it.putInt(arg0); it.putInt(arg1)
                it.putInt(data.size); it.putInt(sum); it.putInt(cmd xor -1)
            }.array()
            synchronized(writeLock) {
                if (!alive.get()) throw IOException("ADB connection is closed")
                if (!transport.write(hdr)) throw IOException("ADB transport write failed (header)")
                if (data.isNotEmpty() && !transport.write(data)) {
                    throw IOException("ADB transport write failed (data)")
                }
            }
        } catch (e: IOException) {
            alive.set(false)
            streams.values.forEach { it.onClose() }
            streams.clear()
            throw e
        }
    }
}
