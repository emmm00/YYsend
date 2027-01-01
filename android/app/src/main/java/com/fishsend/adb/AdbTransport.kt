// Adapted from scrcpy-android (https://github.com/feggaa/scrcpy-android), MIT License,
// Copyright (c) 2026 Laid Feggaa (Rabi3). Modified for YYsend (package renaming, blocking USB connect, larger ADB stream payload).
package com.fishsend.adb

/**
 * Abstract transport for ADB protocol I/O.
 * Implementations: [TlsAdbTransport] (WiFi/TLS) and [UsbAdbTransport] (USB OTG).
 */
interface AdbTransport {
    /** Read exactly [len] bytes. Returns null on error/EOF. */
    fun read(len: Int): ByteArray?

    /** Write all bytes. Returns false on error. */
    fun write(data: ByteArray): Boolean

    /** Unblock any blocking read (e.g. shutdown socket). */
    fun shutdown()

    /** Release all resources. */
    fun close()
}
