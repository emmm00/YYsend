package main

const indexHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>FishSend · 局域网极速传输</title>
<style>
:root{
  --bg:#070b12; --bg2:#0b1220; --card:rgba(23,32,46,.72); --line:rgba(86,124,168,.22);
  --tx:#e8eef7; --dim:#7d8fa8; --ac:#38d0f8; --ac2:#22c55e; --ok:#34d399; --bad:#fb7185;
  --glow:0 0 24px rgba(56,208,248,.16);
}
*{box-sizing:border-box;margin:0;padding:0}
body{
  background:
    radial-gradient(1100px 620px at 12% -8%, rgba(56,208,248,.13), transparent 62%),
    radial-gradient(900px 520px at 96% 4%, rgba(34,197,94,.10), transparent 58%),
    linear-gradient(168deg,var(--bg) 0%,var(--bg2) 52%,#070a10 100%);
  background-attachment:fixed; color:var(--tx);
  font:14px/1.62 "Segoe UI","Microsoft YaHei",system-ui,sans-serif;
  padding:26px 22px 48px; min-height:100vh;
}
.wrap{max-width:1080px;margin:0 auto}

/* ---- header ---- */
header{
  display:flex;align-items:center;gap:14px;flex-wrap:wrap;
  padding:16px 20px;margin-bottom:18px;border-radius:16px;
  background:var(--card);border:1px solid var(--line);
  backdrop-filter:blur(12px);box-shadow:var(--glow);
}
.logo{font-size:26px;line-height:1;filter:drop-shadow(0 0 10px rgba(56,208,248,.55))}
h1{font-size:19px;font-weight:700;letter-spacing:.3px}
h1 b{color:var(--ac)}
.sub{color:var(--dim);font-size:12px;margin-top:1px}
.spacer{flex:1}
.pill{
  font-size:11.5px;padding:4px 11px;border-radius:999px;
  background:rgba(56,208,248,.11);color:var(--ac);border:1px solid rgba(56,208,248,.26);
  white-space:nowrap;
}
.pill.green{background:rgba(52,211,153,.11);color:var(--ok);border-color:rgba(52,211,153,.28)}

/* ---- layout ---- */
.grid{display:grid;grid-template-columns:1.05fr .95fr;gap:16px}
@media (max-width:860px){.grid{grid-template-columns:1fr}}
.card{
  background:var(--card);border:1px solid var(--line);border-radius:16px;
  padding:17px 18px;margin-bottom:16px;backdrop-filter:blur(12px);
  transition:border-color .2s;
}
.card:hover{border-color:rgba(56,208,248,.32)}
.card h2{
  font-size:13.5px;font-weight:700;color:var(--ac);letter-spacing:.4px;
  text-transform:uppercase;margin-bottom:12px;display:flex;align-items:center;gap:8px;
}
.card h2 .ico{font-size:15px;filter:drop-shadow(0 0 6px rgba(56,208,248,.5))}

/* ---- peers ---- */
.peer{
  display:flex;align-items:center;gap:11px;padding:10px 12px;
  border:1px solid var(--line);border-radius:11px;margin-bottom:7px;
  cursor:pointer;transition:all .16s;background:rgba(10,16,26,.5);
}
.peer:hover{border-color:rgba(56,208,248,.45);transform:translateX(2px)}
.peer.sel{
  border-color:var(--ac);background:rgba(56,208,248,.10);
  box-shadow:0 0 0 1px rgba(56,208,248,.28) inset;
}
.peer .dot{width:8px;height:8px;border-radius:50%;background:var(--ac2);flex:0 0 auto;
  box-shadow:0 0 8px rgba(34,197,94,.8);animation:pulse 2.2s infinite}
@keyframes pulse{0%,100%{opacity:1}50%{opacity:.45}}
.peer .meta{flex:1;min-width:0}
.peer .nm{font-weight:600;font-size:13.5px;display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.peer .ad{color:var(--dim);font-size:11.5px;font-variant-numeric:tabular-nums}
.tag{font-size:10.5px;padding:1px 7px;border-radius:6px;background:rgba(56,208,248,.14);
  color:var(--ac);font-weight:600;letter-spacing:.3px}
.tag.busy{background:rgba(251,113,133,.15);color:var(--bad)}
.tag.usb{background:rgba(34,197,94,.15);color:var(--ok)}

/* ---- form ---- */
label{color:var(--dim);font-size:11.5px;display:block;margin:10px 0 5px;letter-spacing:.2px}
textarea,input[type=text],input[type=number],select{
  width:100%;background:rgba(6,10,17,.85);color:var(--tx);
  border:1px solid var(--line);border-radius:10px;padding:9px 11px;
  font:inherit;font-size:13px;transition:border-color .18s,box-shadow .18s;
}
textarea:focus,input:focus,select:focus{
  outline:none;border-color:var(--ac);box-shadow:0 0 0 3px rgba(56,208,248,.12);
}
textarea{height:86px;resize:vertical;font-family:inherit}
.row{display:flex;gap:11px;align-items:flex-end}
.row>*{flex:1}

button{
  background:linear-gradient(135deg,#2ec7f0,#1ea5d8);color:#04121f;border:0;
  border-radius:10px;padding:10px 20px;font-weight:700;font-size:13.5px;
  cursor:pointer;transition:all .16s;font-family:inherit;
  box-shadow:0 3px 14px rgba(46,199,240,.26);
}
button:hover:not(:disabled){filter:brightness(1.1);transform:translateY(-1px);
  box-shadow:0 5px 18px rgba(46,199,240,.36)}
button:active:not(:disabled){transform:translateY(0)}
button:disabled{opacity:.35;cursor:not-allowed;box-shadow:none}
button.ghost{
  background:rgba(56,208,248,.10);color:var(--ac);border:1px solid rgba(56,208,248,.3);
  box-shadow:none;font-weight:600;
}
button.ghost:hover:not(:disabled){background:rgba(56,208,248,.18);box-shadow:none}

.chk{display:flex;gap:8px;align-items:center;color:var(--dim);font-size:12.5px;
  margin-top:10px;cursor:pointer;user-select:none}
.chk input{width:auto;accent-color:var(--ac);cursor:pointer}

/* ---- progress ---- */
.bar{height:9px;background:rgba(6,10,17,.9);border-radius:6px;overflow:hidden;
  margin:8px 0;border:1px solid rgba(86,124,168,.14)}
.bar i{display:block;height:100%;width:0%;border-radius:6px;
  background:linear-gradient(90deg,#0ea5e9,#38d0f8 55%,#5eead4);
  transition:width .35s cubic-bezier(.4,0,.2,1);
  box-shadow:0 0 12px rgba(56,208,248,.55);position:relative}
.bar i::after{
  content:'';position:absolute;inset:0;
  background:linear-gradient(90deg,transparent,rgba(255,255,255,.4),transparent);
  animation:shimmer 1.7s infinite;
}
@keyframes shimmer{0%{transform:translateX(-100%)}100%{transform:translateX(100%)}}

/* ---- job ---- */
.job{
  border:1px solid var(--line);border-radius:12px;padding:13px 14px;
  margin-bottom:9px;background:rgba(10,16,26,.5);transition:border-color .2s;
}
.job:hover{border-color:rgba(56,208,248,.28)}
.job .hd{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.job .id{font-size:11px;color:var(--dim);font-variant-numeric:tabular-nums;
  background:rgba(86,124,168,.12);padding:1px 7px;border-radius:5px}
.job .dst{font-weight:600;font-size:13px;flex:1;min-width:0;overflow:hidden;
  text-overflow:ellipsis;white-space:nowrap}
.speed{font-variant-numeric:tabular-nums;font-weight:700;color:var(--ac)}

/* ---- misc ---- */
.dim{color:var(--dim);font-size:11.5px}
.ok{color:var(--ok);font-weight:600}
.bad{color:var(--bad);font-weight:600}
.kv{display:flex;justify-content:space-between;gap:10px;padding:4px 0;font-size:12.5px}
.kv span:last-child{color:var(--tx);font-variant-numeric:tabular-nums;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap;max-width:62%;text-align:right}
.empty{color:var(--dim);font-size:12.5px;padding:10px 0;text-align:center;
  border:1px dashed rgba(86,124,168,.22);border-radius:10px}
.hint{font-size:11.5px;color:var(--dim);margin-top:8px;line-height:1.55}
.stat-grid{display:grid;grid-template-columns:repeat(3,1fr);gap:9px;margin-top:12px}
.stat{background:rgba(56,208,248,.06);border:1px solid rgba(56,208,248,.16);
  border-radius:9px;padding:9px 10px;text-align:center}
.stat .v{font-size:16px;font-weight:700;color:var(--ac);font-variant-numeric:tabular-nums}
.stat .k{font-size:10.5px;color:var(--dim);margin-top:1px}
</style>
</head>
<body>
<div class="wrap">

<header>
  <div class="logo">🐟</div>
  <div>
    <h1><b>FishSend</b> <span class="dim" id="ver"></span></h1>
    <div class="sub" id="subline">局域网极速传输</div>
  </div>
  <div class="spacer"></div>
  <div class="pill" id="lanPill">— Mbps</div>
</header>

<div class="grid">
<div>

  <div class="card">
    <h2><span class="ico">📡</span>局域网设备</h2>
    <div id="peers"><div class="empty">正在搜索…</div></div>
    <label>手动输入地址（ip 或 ip:端口）</label>
    <input type="text" id="manualAddr" placeholder="192.168.1.20:42990">
  </div>

  <div class="card">
    <h2><span class="ico">🚀</span>发送文件</h2>
    <label>文件 / 文件夹路径（每行一个）</label>
    <textarea id="paths" placeholder="点下面的按钮选择，或直接输入路径&#10;D:\photos&#10;D:\docs\report.pdf"></textarea>
    <div class="row" style="margin-top:10px">
      <div style="display:flex;gap:8px;flex-wrap:wrap">
        <button class="ghost" onclick="pickFiles()">📄 选文件…</button>
        <button class="ghost" onclick="pickDir()">📁 选文件夹…</button>
        <button class="ghost" onclick="$('paths').value=''">清空</button>
      </div>
    </div>
    <div class="row">
      <div>
        <label>并行连接数</label>
        <select id="lanes">
          <option>2</option><option>4</option><option selected>8</option>
          <option>12</option><option>16</option>
        </select>
      </div>
      <div>
        <label>传输方式</label>
        <select id="via">
          <option value="lan">局域网 / USB</option>
        </select>
      </div>
    </div>
    <label class="chk"><input type="checkbox" id="fast"><span>⚡ 极速模式（不保留文件时间戳，小文件快约 30%）</span></label>
    <label class="chk"><input type="checkbox" id="strict"><span>整文件严格校验（xxhash64，稍慢）</span></label>
    <div style="margin-top:14px"><button id="sendBtn" onclick="doSend()">发送</button></div>
    <div class="dim" id="sendMsg" style="margin-top:9px"></div>
  </div>

</div>
<div>

  <div class="card">
    <h2><span class="ico">📥</span>接收</h2>
    <div class="kv"><span class="dim">保存到</span><span id="recvDir">-</span></div>
    <div class="kv"><span class="dim">监听</span><span id="recvAddr">-</span></div>
    <div id="recvState" class="dim" style="margin-top:10px">空闲，等待接收…</div>
    <div class="bar"><i id="recvBar"></i></div>
    <div style="margin-top:10px">
      <button class="ghost" onclick="fetch('/api/open-dir',{method:'POST'})">打开接收目录</button>
    </div>
  </div>

  <div class="card">
    <h2><span class="ico">⚙️</span>设置</h2>
    <label>设备名</label><input type="text" id="cfgName">
    <label>接收目录</label><input type="text" id="cfgDir">
    <label class="chk"><input type="checkbox" id="cfgAuto"><span>自动接受传入文件</span></label>
    <div style="margin-top:12px">
      <button class="ghost" onclick="saveCfg()">保存设置</button>
      <span class="dim" id="cfgMsg" style="margin-left:8px"></span>
    </div>
    <div class="hint">小文件多时把「并行连接数」调到 8 通常最快；<br>长时间大文件传输建议 4~8 条通道稳定跑满带宽。</div>
  </div>

</div>
</div>

<div class="card">
  <h2><span class="ico">📊</span>传输任务</h2>
  <div id="jobs"><div class="empty">还没有任务</div></div>
</div>

</div>
<script>
let selPeer = null, cfgLoaded = false, lastSpeed = 0;
const $ = id => document.getElementById(id);
const mb = b => (b/1e6).toFixed(1);
function esc(s){ return String(s).replace(/[&<>"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c])); }

// 原生选择对话框：走本地后端调 Win32，选完直接拼进路径框。
async function pickFiles(){
  let r;
  try { r = await (await fetch('/api/pick-files')).json(); }
  catch(e){ $('sendMsg').textContent = '调不出文件对话框: ' + e; return; }
  if(!r.ok){ $('sendMsg').textContent = r.error || '选择失败'; return; }
  if(!r.paths || !r.paths.length) return;
  const ta = $('paths');
  const cur = ta.value.split('\n').map(s=>s.trim()).filter(Boolean);
  for(const p of r.paths) if(!cur.includes(p)) cur.push(p);
  ta.value = cur.join('\n');
  $('sendMsg').textContent = '已选 ' + cur.length + ' 项';
}

async function pickDir(){
  let r;
  try { r = await (await fetch('/api/pick-dir')).json(); }
  catch(e){ $('sendMsg').textContent = '调不出文件夹对话框: ' + e; return; }
  if(!r.ok){ $('sendMsg').textContent = r.error || '选择失败'; return; }
  if(!r.path) return;
  const ta = $('paths');
  const cur = ta.value.split('\n').map(s=>s.trim()).filter(Boolean);
  if(!cur.includes(r.path)) cur.push(r.path);
  ta.value = cur.join('\n');
  $('sendMsg').textContent = '已选 ' + cur.length + ' 项';
}

async function poll(){
  let s; try { s = await (await fetch('/api/state')).json(); } catch(e){ return; }
  $('ver').textContent = 'v' + s.version;
  $('subline').textContent = '本机 ' + s.name + ' · ' + (s.localIPs||[]).join(' / ');
  $('recvDir').textContent = s.config.receiveDir;
  $('recvAddr').textContent = s.recvAddr || '-';
  if(!cfgLoaded){
    cfgLoaded = true;
    $('cfgName').value = s.config.name;
    $('cfgDir').value = s.config.receiveDir;
    $('cfgAuto').checked = s.config.autoAccept;
    $('lanes').value = String(s.config.lanes || 8);
    $('fast').checked = !!s.config.fastMode;
  }

  // 顶部链路指示：取当前活跃的速度
  let cur = 0;
  const lr = s.lastRecv;
  if(lr && lr.phase === 'receiving' && lr.stats) cur = lr.stats.speedBps || 0;
  for(const j of (s.jobs||[])) if(j.state==='sending' && j.stats) cur = Math.max(cur, j.stats.speedBps||0);
  lastSpeed = cur;
  $('lanPill').textContent = cur > 0 ? (cur*8/1e6).toFixed(0) + ' Mbps' : '待命';
  $('lanPill').className = cur > 0 ? 'pill green' : 'pill';

  // peers
  const ps = s.peers || [];
  $('peers').innerHTML = ps.length ? ps.map(p =>
    '<div class="peer' + (selPeer===p.addr?' sel':'') + '" onclick="pick(\'' + esc(p.addr) + '\')">' +
      '<span class="dot"></span>' +
      '<span class="meta"><span class="nm">' + esc(p.name) +
        ' <span class="tag">' + esc(p.type) + '</span>' +
        (p.busy?' <span class="tag busy">忙</span>':'') +
      '</span><span class="ad">' + esc(p.addr) + '</span></span>' +
    '</div>').join('')
    : '<div class="empty">正在搜索…（对方需运行 FishSend）</div>';

  // receive
  if(lr && lr.phase === 'receiving' && lr.stats){
    const st = lr.stats, pct = st.totalBytes ? (100*st.sentBytes/st.totalBytes) : 0;
    $('recvState').innerHTML = '<span class="speed">' + (st.speedBps/1e6).toFixed(1) + ' MB/s</span> · ' +
      mb(st.sentBytes) + '/' + mb(st.totalBytes) + ' MB · ' + st.doneFiles + '/' + st.totalFiles + ' 文件';
    $('recvBar').style.width = pct + '%';
  } else if(lr && lr.phase === 'done'){
    const avg = lr.elapsedMs ? (lr.bytes/1e6)/(lr.elapsedMs/1000) : 0;
    $('recvState').innerHTML = (lr.ok
        ? '<span class="ok">✓ 接收完成</span>'
        : '<span class="bad">✗ 接收失败</span>') +
      ' · ' + lr.files + ' 文件 / ' + mb(lr.bytes) + ' MB / 平均 <span class="speed">' +
      avg.toFixed(1) + ' MB/s</span> / ' + (lr.elapsedMs/1000).toFixed(2) + 's';
    $('recvBar').style.width = lr.ok ? '100%' : '0%';
  } else if(lr && lr.phase === 'canceled'){
    const st = lr.stats || {};
    $('recvState').innerHTML = '<span class="bad">✗ 传输已中断</span> · 对方取消或断线，已收 ' +
      mb(st.sentBytes||0) + ' MB 可续传';
    $('recvBar').style.width = '0%';
  } else {
    $('recvState').textContent = '空闲，等待接收…';
    $('recvBar').style.width = '0%';
  }

  // jobs
  const js = (s.jobs||[]).slice().sort((a,b)=>b.id-a.id);
  $('jobs').innerHTML = js.length ? js.map(j => {
    const st = j.stats||{}, pct = st.totalBytes ? (100*st.sentBytes/st.totalBytes) : 0;
    let stat = '', cls = 'dim';
    if(j.state==='done' && j.result){
      stat = '<span class="ok">✓ 完成</span> · ' + j.result.files + ' 文件 / ' + mb(j.result.bytes) +
        ' MB · 平均 <span class="speed">' + j.result.avgMBps.toFixed(1) + ' MB/s</span>' +
        (j.result.skipped ? ' · 跳过 ' + j.result.skipped : '');
    } else if(j.state==='error'){
      stat = '<span class="bad">✗ ' + esc(j.error||'失败') + '</span>';
    } else if(j.state==='canceled'){
      stat = '<span class="bad">已取消</span>';
    } else if(j.state==='walking'){
      stat = '扫描文件中…';
    } else {
      stat = '<span class="speed">' + ((st.speedBps||0)/1e6).toFixed(1) + ' MB/s</span> · ' +
        mb(st.sentBytes||0) + '/' + mb(st.totalBytes||0) + ' MB · ' +
        (st.doneFiles||0) + '/' + (st.totalFiles||0) + ' 文件';
    }
    const run = (j.state==='sending'||j.state==='walking');
    return '<div class="job"><div class="hd">' +
      '<span class="id">#' + j.id + '</span>' +
      '<span class="dst">→ ' + esc(j.peer) + '</span>' +
      (run ? '<button class="ghost" style="padding:3px 12px;font-size:12px" onclick="cancelJob(' + j.id + ')">取消</button>' : '') +
      '</div>' +
      '<div class="bar"><i style="width:' + (j.state==='done'?100:pct) + '%"></i></div>' +
      '<div class="' + cls + '">' + stat + '</div>' +
      '<div class="dim" style="margin-top:3px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">' +
        j.paths.map(esc).join(' , ') + '</div></div>';
  }).join('') : '<div class="empty">还没有任务</div>';
}

function pick(addr){ selPeer = addr; $('manualAddr').value = addr; }

async function doSend(){
  const paths = $('paths').value.split('\n').map(x=>x.trim()).filter(Boolean);
  const addr = $('manualAddr').value.trim() || selPeer;
  if(!addr){ $('sendMsg').textContent = '先选一个设备或填地址'; return; }
  if(!paths.length){ $('sendMsg').textContent = '填至少一个文件/文件夹路径'; return; }
  $('sendBtn').disabled = true;
  $('sendMsg').textContent = '提交中…';
  try {
    const r = await (await fetch('/api/send', {
      method:'POST', headers:{'Content-Type':'application/json'},
      body: JSON.stringify({
        addr, paths,
        lanes: +$('lanes').value,
        strict: $('strict').checked,
        noMTime: $('fast').checked
      })
    })).json();
    $('sendMsg').textContent = r.error ? ('✗ ' + r.error) : '已提交任务 #' + r.id;
  } catch(e){ $('sendMsg').textContent = '✗ ' + e; }
  $('sendBtn').disabled = false;
}

async function cancelJob(id){
  await fetch('/api/cancel', {method:'POST', body: JSON.stringify({id})});
}

async function saveCfg(){
  const r = await (await fetch('/api/config', {
    method:'POST', headers:{'Content-Type':'application/json'},
    body: JSON.stringify({
      name: $('cfgName').value,
      receiveDir: $('cfgDir').value,
      autoAccept: $('cfgAuto').checked,
      lanes: +$('lanes').value,
      fastMode: $('fast').checked
    })
  })).json();
  $('cfgMsg').textContent = r.ok ? '已保存（接收目录改动需重启生效）' : (r.error||'失败');
}

setInterval(poll, 500);
poll();

// 心跳：让后端知道界面还开着；关掉窗口后后端会自己收工，不留幽灵进程。
function ping(){ fetch('/api/ping').catch(()=>{}); }
ping();
setInterval(ping, 5000);
</script>
</body>
</html>`
