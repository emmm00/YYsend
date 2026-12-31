package main

const backupPageHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>YYsend 电脑备份</title>
<style>
:root{
  --bg:#0b1017; --bg2:#0f151e; --card:#121a24; --card2:#162231; --line:#1e2a3a; --line2:#2a3a4f;
  --ink:#e9f1fb; --ink2:#b7c4d6; --ink3:#7f8fa4; --ink4:#5b6b80;
  --acc:#2ee6a6; --acc2:#1fb885; --accDim:rgba(46,230,166,.12); --accLine:rgba(46,230,166,.45);
  --bad:#ff5d6c; --warn:#ffc04a; --info:#7dd3fc;
}
*{box-sizing:border-box}
::-webkit-scrollbar{width:7px;height:7px}
::-webkit-scrollbar-track{background:transparent}
::-webkit-scrollbar-thumb{background:rgba(255,255,255,.16);border-radius:999px}
::-webkit-scrollbar-thumb:hover{background:rgba(255,255,255,.3)}
html,body{height:100%;margin:0}
body{background:var(--bg);color:var(--ink);font:13.5px/1.5 -apple-system,"Segoe UI","Microsoft YaHei UI","PingFang SC",sans-serif;overflow:hidden}
body{background:radial-gradient(1100px 420px at 12% -8%,rgba(46,230,166,.10),transparent 60%),radial-gradient(900px 380px at 100% 0,rgba(125,211,252,.07),transparent 60%),var(--bg)}
#app{height:100%;display:flex;flex-direction:column}
.top{flex:none;padding:10px 16px 8px;border-bottom:1px solid var(--line);background:linear-gradient(180deg,#101927,#0c121b)}
.brand{display:flex;align-items:center;gap:12px;margin-bottom:10px}
.brand .logo{width:38px;height:38px;border-radius:11px;flex:none;display:grid;place-items:center;background:linear-gradient(145deg,#1fbf92,#0f8f6c);box-shadow:0 6px 18px rgba(31,191,146,.25),inset 0 1px 0 rgba(255,255,255,.25);color:#04231a;font-weight:800;font-size:17px}
.brand h1{margin:0;font-size:17px;font-weight:700;letter-spacing:.3px}
.brand p{margin:2px 0 0;font-size:12px;color:var(--ink3)}
.brand .sp{flex:1}
.status{display:flex;gap:10px;align-items:center;flex-wrap:wrap;font-size:12.5px;color:var(--ink2)}
.chip{display:inline-flex;align-items:center;gap:6px;padding:4px 10px;border-radius:999px;border:1px solid var(--line2);background:var(--card);white-space:nowrap}
.chip .dot{width:8px;height:8px;border-radius:50%;background:var(--ink4)}
.chip.ok .dot{background:var(--acc)}
.chip.err .dot{background:var(--bad)}
.chip.warn .dot{background:var(--warn)}
.chip b{font-weight:600;color:var(--ink)}
.sp{flex:1}
.tabs{display:flex;gap:4px;margin-top:10px;background:var(--card);border:1px solid var(--line);border-radius:10px;padding:3px;width:max-content}
.tabs button{border:0;background:transparent;color:var(--ink3);padding:6px 16px;border-radius:8px;cursor:pointer;font:inherit;font-size:13px}
.tabs button.on{background:var(--card2);color:var(--ink);box-shadow:inset 0 0 0 1px var(--line2)}
.view{flex:1;min-height:0;display:flex;flex-direction:column;padding:10px 14px 0;gap:8px;overflow:hidden}
.view[hidden]{display:none}
.bar{display:flex;gap:8px;align-items:center;flex:none}
input[type=text],input[type=password],input[type=number]{height:34px;padding:0 11px;border-radius:9px;border:1px solid var(--line2);background:#0a0f16;color:var(--ink);outline:none;font:inherit;font-size:13px;min-width:0}
input:focus{border-color:var(--accLine);box-shadow:0 0 0 3px rgba(46,230,166,.10)}
input[readonly]{color:var(--ink2);background:#0c121b}
.search{flex:1}
.btn{height:34px;padding:0 13px;border-radius:9px;border:1px solid var(--line2);background:var(--card);color:var(--ink);cursor:pointer;font:inherit;font-size:13px;white-space:nowrap;transition:background .15s,border-color .15s,opacity .15s}
.btn:hover{background:var(--card2);border-color:#36506c}
.btn:disabled{opacity:.45;cursor:default;filter:saturate(.45)}
.btn.acc{background:var(--acc);border-color:var(--acc);color:#04231a;font-weight:600}
.btn.acc:hover{background:#3cf0b1}
.btn.ghost{background:transparent}
.btn.sm{height:28px;padding:0 10px;font-size:12px}
.btn.bad{border-color:rgba(255,93,108,.5);color:#ffb4ba}
.list{flex:1 1 0;min-height:80px;overflow:auto;overscroll-behavior:contain;border:1px solid var(--line);border-radius:12px;background:var(--card);padding:4px;user-select:none;-webkit-user-select:none}
.row{display:flex;align-items:center;gap:10px;padding:9px 10px;border-radius:9px;cursor:pointer;user-select:none;-webkit-user-select:none}
.row:hover{background:rgba(255,255,255,.035)}
.row.sel{background:rgba(46,230,166,.08)}
.row+.row{border-top:1px solid rgba(255,255,255,.04)}
.row input[type=checkbox]{width:16px;height:16px;accent-color:var(--acc);flex:none;margin:0}
.appic{width:32px;height:32px;flex:none;border-radius:8px;object-fit:cover;background:#0d141d;box-shadow:inset 0 0 0 1px rgba(255,255,255,.05)}
.appic.ph{display:grid;place-items:center;font-size:12px;font-weight:600;color:#9fb3c8;background:#182536}
.selhint{flex:none;font-size:11.5px;color:var(--ink4);line-height:1.5;padding:0 2px}
#marqueeBox{position:fixed;display:none;z-index:9999;border:1px solid rgba(46,230,166,.9);background:rgba(46,230,166,.12);border-radius:4px;pointer-events:none;box-shadow:0 0 0 1px rgba(46,230,166,.15)}
.row .meta{min-width:0;flex:1}
.row .t1{font-size:13.5px;color:var(--ink);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.row .t2{font-size:11.5px;color:var(--ink4);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;margin-top:1px}
.row .rt{font-size:11.5px;color:var(--ink3);white-space:nowrap;flex:none;text-align:right}
.row .delb{flex:none;height:28px;padding:0 10px;font-size:12px;color:#ff9aa3;border:1px solid rgba(255,93,108,.35);background:transparent;border-radius:8px;cursor:pointer;margin-right:4px}
.row .delb:hover{background:rgba(255,93,108,.12);border-color:rgba(255,93,108,.65)}
.empty{padding:36px 14px;text-align:center;color:var(--ink4);font-size:12.5px;line-height:1.8}
.histrow{cursor:default}
.hkind{flex:none;min-width:38px;text-align:center;font-size:11.5px;font-weight:600;padding:3px 8px;border-radius:7px}
.hkind.bak{background:rgba(46,230,166,.12);color:var(--acc);border:1px solid rgba(46,230,166,.3)}
.hkind.rest{background:rgba(125,211,252,.12);color:var(--info);border:1px solid rgba(125,211,252,.3)}
.histrow.ok .t2{color:#6ee7b0}
.histrow.bad .t2{color:#ffb4ba}
.foot{flex:none;padding:8px 0 12px;display:flex;gap:10px;align-items:center;justify-content:space-between}
.foot .sel{font-size:12.5px;color:var(--ink3)}
.job{flex:0 1 auto;min-height:0;max-height:36vh;overflow-y:auto;overscroll-behavior:contain;border:1px solid var(--line2);border-radius:12px;background:var(--card);padding:10px 12px;margin-bottom:2px}
.job.compact{flex:none;max-height:none;overflow:visible;padding:8px 12px}
.job.compact .msg{margin-top:4px}
.job[hidden]{display:none}
.job .jh{display:flex;align-items:center;gap:8px;font-size:13px}
.job .jh b{font-weight:600}
.job .jh .st{font-size:12px;color:var(--ink3)}
.job .bar2{height:6px;border-radius:6px;background:#0a0f16;overflow:hidden;margin:8px 0 6px;border:1px solid var(--line)}
.job .bar2 i{display:block;height:100%;width:0;background:linear-gradient(90deg,var(--acc2),var(--acc));transition:width .3s}
.job .msg{font-size:12px;color:var(--ink3);white-space:pre-wrap;word-break:break-word}
.job.err{border-color:rgba(255,93,108,.45)}
.job.err .msg{color:#ffb4ba}
.job.done{border-color:var(--accLine)}
.job .stages{margin-top:6px;font-size:11.5px;color:var(--ink4);max-height:84px;overflow:auto;line-height:1.6}
.strip{flex:none;display:none;align-items:center;gap:10px;margin:2px 0 8px;padding:8px 12px;border:1px solid var(--accLine);border-radius:10px;background:linear-gradient(90deg,rgba(46,230,166,.10),rgba(46,230,166,.03));font-size:12.5px;color:var(--ink2);cursor:pointer}
.strip.on{display:flex}
.strip.err{border-color:rgba(255,93,108,.5);background:rgba(255,93,108,.06)}
.strip.done{border-color:var(--line2);background:rgba(255,255,255,.02)}
.strip .sb{flex:1;min-width:110px;height:8px;border-radius:8px;background:#0a0f16;border:1px solid var(--line);overflow:hidden}
.strip .sb i{display:block;height:100%;width:0;background:linear-gradient(90deg,var(--acc2),var(--acc));transition:width .4s}
.strip b{color:var(--ink);font-weight:600;white-space:nowrap}
.strip span{white-space:nowrap}
.strip .sel{color:var(--ink4);font-size:11.5px}
.pkg{margin-top:9px;border-top:1px solid var(--line);padding-top:8px}
.pkg .ph{display:flex;align-items:center;gap:8px;font-size:12.5px;color:var(--ink2);margin-bottom:5px}
.pkg .ph .st{font-size:11.5px;color:var(--ink4)}
.ptype{display:flex;align-items:center;gap:8px;padding:2.5px 0;font-size:12px;color:var(--ink3)}
.ptype .nm{width:62px;flex:none;color:var(--ink2)}
.ptype .pb{width:120px;flex:none;height:6px;border-radius:6px;background:#0a0f16;border:1px solid var(--line);overflow:hidden}
.ptype .pb i{display:block;height:100%;background:var(--acc);width:0;transition:width .3s}
.ptype .pc{flex:1;min-width:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.ptype.done .pc{color:#8fe3c8}
.ptype.err .pc{color:#ffb4ba}
.ptype.idle{opacity:.55}
.block{border:1px solid var(--line);border-radius:12px;background:var(--card);padding:14px 14px 12px;margin-bottom:12px}
.block h4{margin:0 0 4px;font-size:13.5px;font-weight:600}
.block .desc{font-size:12px;color:var(--ink4);line-height:1.65;margin-bottom:10px}
.repohead{display:flex;align-items:center;gap:10px;margin:2px 0 8px}
.repolist{display:grid;grid-template-columns:repeat(auto-fill,minmax(250px,1fr));gap:10px}
.repocard{border:1px solid var(--line2);border-radius:12px;background:#0f1620;padding:11px 12px;cursor:pointer;text-align:left;color:inherit;transition:border-color .15s,background .15s}
.repocard:hover{border-color:#3d556c;background:#121c29}
.repocard.on{border-color:var(--accLine);background:rgba(46,230,166,.08);box-shadow:0 0 0 1px rgba(46,230,166,.25)}
.repocard .rn{display:flex;align-items:center;gap:8px;font-size:13.5px;font-weight:600;color:var(--ink)}
.repocard .rn .rb{font-size:11px;font-weight:600;padding:1px 7px;border-radius:99px;background:rgba(46,230,166,.15);color:var(--acc);border:1px solid rgba(46,230,166,.3)}
.repocard .rp{font-size:11.5px;color:var(--ink4);margin-top:5px;word-break:break-all;line-height:1.4}
.repocard .rm{font-size:12px;color:var(--ink3);margin-top:7px}
.repocard .racts{display:flex;gap:6px;margin-top:8px;justify-content:flex-end}
.repocard .racts .btn{height:26px;padding:0 9px;font-size:12px}
#hubAdv summary{cursor:pointer;font-size:13.5px;font-weight:600;color:var(--ink);padding:2px 0;user-select:none}
.grid{display:grid;grid-template-columns:128px minmax(0,1fr);gap:9px 10px;align-items:center}
.grid label{font-size:12.5px;color:var(--ink3)}
.grid .inline{display:flex;gap:8px;align-items:center;min-width:0}
.grid .inline input{flex:1}
.check{display:flex;align-items:center;gap:8px;font-size:13px;color:var(--ink2);cursor:pointer}
.check input{width:16px;height:16px;accent-color:var(--acc)}
.copy{height:28px;padding:0 9px;font-size:12px;border-radius:8px;border:1px solid var(--line2);background:var(--card2);color:var(--ink2);cursor:pointer;flex:none}
.copy:hover{border-color:var(--accLine);color:var(--ink)}
.mono{font-family:ui-monospace,Consolas,"Cascadia Mono",monospace;font-size:12.5px}
.hint{font-size:12px;color:var(--ink4);line-height:1.7}
ul.urls{margin:6px 0 0;padding:0;list-style:none;font-size:12px;color:var(--ink2)}
ul.urls li{padding:3px 0}
.settings{overflow:auto;padding-bottom:14px}
.switch{display:flex;align-items:center;gap:10px;cursor:pointer;user-select:none}
.switch input{width:16px;height:16px;accent-color:var(--acc)}
.toast{position:fixed;left:50%;bottom:18px;transform:translate(-50%,10px);padding:8px 16px;border-radius:10px;background:#182536;border:1px solid var(--line2);color:var(--ink);font-size:12.5px;opacity:0;pointer-events:none;transition:all .2s;z-index:9}
.toast.on{opacity:1;transform:translate(-50%,0)}
.toast.bad{border-color:rgba(255,93,108,.5);color:#ffc2c7}
.toast.good{border-color:var(--accLine);color:#b9f7e6}
</style>
</head>
<body>
<div id="app">
  <div class="top">
    <div class="status">
      <span class="chip" id="cDev"><i class="dot"></i><span id="devText">手机：检测中…</span></span>
      <span class="chip" id="cLink"><i class="dot"></i><span id="linkText">连接方式：—</span></span>
      <span class="chip" id="cWifi"><i class="dot"></i><span id="wifiText">WiFi：读取中…</span></span>
      <span class="chip" id="cHub"><i class="dot"></i><span id="hubText">电脑备份：读取中…</span></span>
      <span class="sp"></span>
      <button class="btn sm ghost" id="btnOpenHub">打开备份文件夹</button>
      <button class="btn sm acc" id="btnPrep">连接手机</button>
      <button class="btn sm ghost" id="btnRefreshAll">刷新</button>
    </div>
    <div class="hint" id="prepHint" style="display:none;margin-top:8px;line-height:1.7"></div>
    <div class="strip" id="jobStrip"></div>
    <div class="tabs">
      <button data-tab="backup" class="on">备份到电脑</button>
      <button data-tab="restore">恢复到手机</button>
    </div>
  </div>

  <div class="view" id="v-backup">
    <div class="bar">
      <input type="text" class="search" id="appSearch" placeholder="搜索应用名称或包名…" spellcheck="false">
      <button class="btn sm" id="btnSelAll">全选</button>
      <button class="btn sm ghost" id="btnSelInv">反选</button>
      <button class="btn sm ghost" id="btnSelNone">清空</button>
      <button class="btn sm" id="btnLoadApps">刷新应用列表</button>
    </div>
    <div class="selhint">单击行单选 · 点复选框独立切换 · Ctrl+点击 加选/取消 · Shift+点击 连选 · 在列表里按住鼠标拖动可框选（按住 Ctrl 拖动=追加）</div>
    <div class="list" id="appList"><div class="empty">手机连接后会自动显示应用<br>也可以点右上角「刷新应用列表」</div></div>
    <div class="job" id="jobBackup" hidden></div>
    <div class="foot">
      <span class="sel" id="appSelInfo">未选择应用</span>
      <button class="btn acc" id="btnStartBackup" disabled>备份所选到电脑</button>
    </div>
  </div>

  <div class="view" id="v-restore" hidden>
    <div class="bar">
      <input type="text" class="search" id="snapSearch" placeholder="搜索备份里的应用名称或包名…" spellcheck="false">
      <button class="btn sm ghost" id="btnSnapInv">反选</button>
      <button class="btn sm ghost" id="btnSnapNone">清空</button>
      <button class="btn sm" id="btnLoadSnaps">刷新列表</button>
    </div>
    <div class="selhint">单击行单选 · 点复选框独立切换 · Ctrl+点击 加选/取消 · Shift+点击 连选 · 在列表里按住鼠标拖动可框选（按住 Ctrl 拖动=追加）</div>
    <div class="list" id="snapList"><div class="empty">点「刷新列表」查看电脑上的备份</div></div>
    <div class="job" id="jobRestore" hidden></div>
    <div class="foot">
      <span class="sel" id="snapSelInfo">未选择备份</span>
      <button class="btn acc" id="btnStartRestore" disabled>恢复到手机</button>
    </div>
  </div>

  <div class="view" id="v-history" hidden>
    <div class="bar">
      <div style="font-size:14px;font-weight:600;color:var(--ink)">备份和恢复的历史</div>
      <span class="sp"></span>
      <button class="btn sm" id="btnLoadHistory">刷新</button>
    </div>
    <div class="list" id="historyList"><div class="empty">加载中…</div></div>
  </div>

  <div class="view settings" id="v-settings" hidden>
    <div class="block">
      <h4>备份仓库</h4>
      <div class="desc">备份和恢复都使用下面选中的仓库。可以在同一个文件夹里建多个仓库，分开保存不同手机或不同用途的备份。</div>
      <div class="repohead">
        <span id="repoCount" class="hint">正在读取仓库…</span>
        <span class="sp"></span>
        <button class="btn sm acc" id="btnNewRepo">＋ 新增仓库</button>
      </div>
      <div class="repolist" id="repoList"></div>
      <div class="hint" id="repoHint" style="margin-top:8px"></div>
    </div>

    <div class="block">
      <details id="hubAdv">
      <summary>高级设置（仓库文件夹、端口、账号）</summary>
      <div class="desc" style="margin-top:10px">一般不用改。仓库文件夹是所有仓库所在的根目录；端口和账号改完需要保存。</div>
      <h4>电脑上的备份文件夹</h4>
      <div class="grid">
        <label>状态</label><div class="hint" id="hubStateText">—</div>
        <label>访问地址</label><div><ul class="urls" id="hubUrls"></ul></div>
        <label>启用</label><label class="switch"><input type="checkbox" id="hubEnabled"> <span>开启电脑备份</span></label>
        <label>端口</label><div class="inline"><input type="number" id="hubPort" min="1" max="65535" style="width:120px"></div>
        <label>仓库文件夹</label><div class="inline"><input type="text" id="hubDir" readonly class="mono"><button class="btn sm" id="btnHubPick">选择…</button><button class="btn sm" id="btnHubOpen">打开</button></div>
        <label>用户名</label><div class="inline"><input type="text" id="hubUser" spellcheck="false"></div>
        <label>密码</label><div class="inline"><input type="text" id="hubPass" spellcheck="false" class="mono"><button class="copy" id="btnCopyHubPass">复制</button></div>
      </div>
      <div class="bar" style="margin-top:12px">
        <button class="btn acc" id="btnSaveHub">保存并应用</button>
        <span class="hint" id="hubLast"></span>
      </div>
      </details>
    </div>

    <div class="block">
      <h4>连接方式（一般不用改）</h4>
      <div class="desc">手机连上电脑后会自动完成设置。默认用 USB 数据线传输，速度最快。</div>
      <div class="grid">
        <label>电脑地址</label><div class="inline"><input type="text" id="cliEndpoint" placeholder="自动：http://局域网IP:端口" spellcheck="false" class="mono"><button class="btn sm" id="btnUseAuto">自动</button></div>
        <label>仓库名</label><div class="inline"><input type="text" id="cliCloudName" spellcheck="false"></div>
        <label>仓库路径</label><div class="inline"><input type="text" id="cliRemote" spellcheck="false" class="mono"></div>
        <label>restic 口令</label><div class="inline"><input type="text" id="cliResticPass" spellcheck="false" class="mono"><button class="copy" id="btnCopyRestic">复制</button></div>
        <label>ADB 转发端口</label><div class="inline"><input type="number" id="cliLocalPort" min="1024" max="65535" style="width:120px"></div>
        <label>连接方式</label><label class="check"><input type="checkbox" id="cliUseUSB"> <span>改用 WiFi 传输（不推荐，比 USB 慢很多）</span></label>
        <label>USB 数据端口</label><div class="inline"><input type="number" id="cliUsbPort" min="1024" max="65535" style="width:130px"><span class="hint">平板侧本地端口（默认 42994），经 USB 线转发到电脑仓库；提示需保持 USB 连接</span></div>
      </div>
      <div class="bar" style="margin-top:12px">
        <button class="btn acc" id="btnSaveClient">保存配对设置</button>
      </div>
      <div class="hint" style="margin-top:10px" id="pairHint"></div>
    </div>
  </div>
</div>
<div id="marqueeBox"></div>
<div class="toast" id="toast"></div>

<script>
(function(){
'use strict';
function $(id){ return document.getElementById(id); }
function esc(s){ return String(s==null?'':s).replace(/[&<>"']/g, function(c){ return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]; }); }
function fmtBytes(n){
  n = Number(n)||0;
  if(n < 1024) return n + ' B';
  var u = ['KB','MB','GB','TB'], i = -1;
  do { n /= 1024; i++; } while(n >= 1024 && i < u.length-1);
  return n.toFixed(n >= 100 ? 0 : (n >= 10 ? 1 : 2)) + ' ' + u[i];
}
function fmtTime(ms){
  if(!ms) return '';
  var d = new Date(Number(ms));
  function p(x){ return x < 10 ? '0'+x : ''+x; }
  return d.getFullYear() + '-' + p(d.getMonth()+1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
}
function toast(msg, kind){
  var t = $('toast'); t.textContent = msg; t.className = 'toast on' + (kind ? ' ' + kind : '');
  clearTimeout(toast._t); toast._t = setTimeout(function(){ t.className = 'toast'; }, 3200);
}
function showHint(text, kind){
  var el = $('prepHint');
  if(!el) return;
  if(!text){ el.style.display = 'none'; el.textContent = ''; return; }
  el.style.display = 'block';
  el.style.color = kind === 'bad' ? '#ffb4ba' : (kind === 'good' ? '#a7f3d0' : '#ffc04a');
  el.textContent = text;
}
function api(method, path, body, timeoutMs){
  var opt = { method: method, headers: {} };
  if(body !== undefined && body !== null){ opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
  var ctl = null, timer = null;
  if(window.AbortController){ ctl = new AbortController(); opt.signal = ctl.signal; timer = setTimeout(function(){ ctl.abort(); }, timeoutMs || 120000); }
  return fetch(path, opt).then(function(r){ return r.json(); }).then(function(d){
    if(timer) clearTimeout(timer);
    if(!d || d.ok === false){ var e = new Error((d && d.error) || '请求失败'); e.data = d; throw e; }
    return d;
  }).catch(function(e){
    if(timer) clearTimeout(timer);
  if(e && e.name === 'AbortError') throw new Error('请求超时，请确认手机还连着电脑');
    throw e;
  });
}
function copyText(s){
  if(navigator.clipboard && navigator.clipboard.writeText){
    navigator.clipboard.writeText(s).then(function(){ toast('已复制', 'good'); }, function(){ fallbackCopy(s); });
  } else { fallbackCopy(s); }
}
function fallbackCopy(s){
  var ta = document.createElement('textarea'); ta.value = s; document.body.appendChild(ta); ta.select();
  try { document.execCommand('copy'); toast('已复制', 'good'); } catch(e){ toast('复制失败', 'bad'); }
  document.body.removeChild(ta);
}

var S = {
  tab: 'backup',
  apps: [], appsLoaded: false, appQuery: '', selApps: {},
  snaps: [], snapsLoaded: false, snapQuery: '', selSnaps: {},
  anchorApps: null, anchorSnaps: null, suppressClick: false, drag: null,
  job: null, jobTimer: null, hub: null, client: null, endpoint: '',
  busyApps: false, busySnaps: false
};

// ---------- tabs ----------
function showTab(t){
  S.tab = t;
  var bs = document.querySelectorAll('.tabs button');
  for(var i=0;i<bs.length;i++){ bs[i].classList.toggle('on', bs[i].getAttribute('data-tab') === t); }
  $('v-backup').hidden = t !== 'backup';
  $('v-restore').hidden = t !== 'restore';
  $('v-settings').hidden = t !== 'settings';
  $('v-history').hidden = t !== 'history';
  if(t === 'settings'){ fillSettings(); }
  if(t === 'restore' && !S.snapsLoaded && !S.busySnaps){ loadSnaps(); }
  if(t === 'history'){ loadBackupHistory(); }
  if(typeof renderStrip === 'function'){ renderStrip(S.job); }
}
(function(){
  var bs = document.querySelectorAll('.tabs button');
  for(var i=0;i<bs.length;i++){ bs[i].addEventListener('click', function(){ showTab(this.getAttribute('data-tab')); }); }
})();

// ---------- state / header ----------
function renderState(){
  var b = (S.state && S.state.backup) || {};
  var hub = b.hub || {};
  S.hub = hub;
  if(!S.client || !S._clientTouched){ S.client = b.client || null; }
  S.endpoint = b.endpoint || '';
  $('cHub').className = 'chip ' + (hub.running ? 'ok' : (hub.error ? 'err' : 'off'));
  $('hubText').textContent = hub.running ? '电脑备份：已开启' : (hub.error ? '电脑备份：开启失败' : '电脑备份：已关闭');
  var lk = $('cLink');
  if(lk){
    if(hub.running && S.devOk){
      if(b.usbData){ lk.className = 'chip ok'; $('linkText').textContent = '连接方式：USB + WiFi'; }
      else { lk.className = 'chip warn'; $('linkText').textContent = '连接方式：WiFi'; }
    } else { lk.className = 'chip'; $('linkText').textContent = '连接方式：—'; }
  }
  // 当前 WiFi 协商速率（来自电脑端 /api/state.linkStatus.wifi）
  var wl = $('cWifi');
  if(wl){
    var wf = (S.state && S.state.linkStatus && S.state.linkStatus.wifi) || [];
    var w0 = wf.length ? wf[0] : null;
    if(!w0){
      wl.className = 'chip'; $('wifiText').textContent = 'WiFi：未连接'; wl.title = '';
    } else {
      var wrate = Number(w0.rateMbps) || 0;
      var wslow = wrate > 0 && wrate < 400;
      wl.className = 'chip ' + (wslow ? 'warn' : 'ok');
      $('wifiText').textContent = 'WiFi：' + (w0.band || '已连接') + (wrate > 0 ? (' · ' + wrate + ' Mbps') : '') + (wslow ? '（较慢，建议开热点）' : '');
      wl.title = wslow ? '局域网互传不消耗移动流量，手机连着校园网时也可以开热点直连' : '';
    }
  }
  renderSettingsStatus();
}
function refreshState(){
  return fetch('/api/state').then(function(r){ return r.json(); }).then(function(d){
    S.state = d;
    var hub = (d.backup && d.backup.hub) || {};
    var now = Date.now();
    if(S._hb && now > S._hb.t + 300){
      var dt = (now - S._hb.t) / 1000;
      var o = Math.max(0, ((hub.bytesOut || 0) - S._hb.out) / dt);
      var i = Math.max(0, ((hub.bytesIn || 0) - S._hb.in) / dt);
      // 做一点平滑，避免单次轮询的突发流量造成速率数字乱跳/虚高。
      S._hbOut = S._hbOut ? (S._hbOut * 0.6 + o * 0.4) : o;
      S._hbIn = S._hbIn ? (S._hbIn * 0.6 + i * 0.4) : i;
    }
    S._hb = { t: now, out: hub.bytesOut || 0, in: hub.bytesIn || 0 };
    renderState();
    if(S.job) renderStrip(S.job);
    else autoDiscoverJob();
    var n2 = Date.now();
    if(!S._lastDev || n2 - S._lastDev > 4000){ S._lastDev = n2; refreshDeviceChip(false); }
    // 停留在仓库设置页时定期刷新仓库列表：手动在资源管理器里删了/改了仓库也能及时反映出来。
    if(S.tab === 'settings' && n2 - (S._repoLoadAt || 0) > 3000){ loadRepos(); }
    return d;
  }).catch(function(){});
}
setInterval(refreshState, 2500);

// ---------- apps ----------
function appKey(a){ return a.packageName + '|' + a.userId; }
function visibleApps(){
  var q = S.appQuery.trim().toLowerCase();
  return S.apps.filter(function(a){
    if(!q) return true;
    return (a.label || '').toLowerCase().indexOf(q) >= 0 || (a.packageName || '').toLowerCase().indexOf(q) >= 0;
  });
}
// ---------- 选择：单击 / Ctrl / Shift / 鼠标框选 ----------
function selCount(sel){ var n = 0; for(var k in sel){ if(Object.prototype.hasOwnProperty.call(sel,k) && sel[k]) n++; } return n; }
function updateAppFooter(){
  var n = selCount(S.selApps);
  $('appSelInfo').textContent = n ? ('已选 ' + n + ' 个应用 · 共 ' + S.apps.length + ' 个') : ('共 ' + S.apps.length + ' 个应用');
  $('btnStartBackup').disabled = !n || (S.job && S.job.state === 'running');
  $('btnStartBackup').textContent = n ? ('备份所选 ' + n + ' 个到电脑') : '备份所选到电脑';
}
function updateSnapFooter(){
  var n = selCount(S.selSnaps);
  $('snapSelInfo').textContent = n ? ('已选 ' + n + ' 个备份') : ('共 ' + S.snaps.length + ' 个备份');
  $('btnStartRestore').disabled = !n || (S.job && S.job.state === 'running');
  $('btnStartRestore').textContent = n ? ('恢复所选的 ' + n + ' 个应用到手机') : '恢复到手机';
}
function iconHtml(item){
  var name = (item && (item.label || item.packageName)) || '?';
  var ch = name.trim().charAt(0).toUpperCase() || '?';
  if(item && item.icon){ return '<img class="appic" alt="" src="' + item.icon + '">'; }
  return '<div class="appic ph">' + esc(ch) + '</div>';
}
function appSizeText(a){
  if(a.sizeBytes && Number(a.sizeBytes) > 0) return fmtBytes(a.sizeBytes);
  return '—';
}
function appSizeTitle(a){
  if(a.sizeSource === 'root'){
    return '安装包 ' + fmtBytes(a.appBytes || 0) + ' · 应用数据 ' + fmtBytes(a.dataBytes || 0) + (((a.externalBytes || 0) > 0) ? ' · 额外文件 ' + fmtBytes(a.externalBytes) : '');
  }
  if(a.sizeSource === 'storage'){
    return '应用 ' + fmtBytes(a.appBytes) + ' · 数据 ' + fmtBytes(a.dataBytes) + ' · 缓存 ' + fmtBytes(a.cacheBytes);
  }
  if(a.sizeSource === 'archive') return '备份归档大小';
  return '';
}
function renderApps(){
  var box = $('appList');
  if(!S.appsLoaded){
    box.innerHTML = '<div class="empty">手机连接后会自动显示应用<br>也可以点右上角「刷新应用列表」</div>';
  } else {
    var list = visibleApps();
    if(!list.length){
      box.innerHTML = '<div class="empty">' + (S.apps.length ? '没有匹配的应用' : '没读到应用。请确认手机上的 YYsend 已获得 root，再点「刷新应用列表」') + '</div>';
    } else {
      var h = '';
      for(var i=0;i<list.length;i++){
        var a = list[i], k = appKey(a), on = !!S.selApps[k];
        var rt = (a.lastBackupTime ? ('上次备份 ' + fmtTime(a.lastBackupTime)) : '') + (a.system ? ' · 系统' : '');
        var st = appSizeTitle(a);
        var sz = appSizeText(a);
        var szHtml = ((sz && sz !== '—') || rt) ? ('<div class="rt"' + (st ? ' title="' + esc(st) + '"' : '') + '>' + esc(sz !== '—' ? sz : '') + (rt ? '<br>' + esc(rt) : '') + '</div>') : '';
        h += '<div class="row' + (on ? ' sel' : '') + '" data-app="' + esc(k) + '">' +
          '<input type="checkbox" ' + (on ? 'checked' : '') + '>' +
          iconHtml(a) +
          '<div class="meta"><div class="t1">' + esc(a.label || a.packageName) + '</div><div class="t2">' + esc(a.packageName) + (a.versionName ? ' · ' + esc(a.versionName) : '') + '</div></div>' +
          szHtml + '</div>';
      }
      box.innerHTML = h;
    }
  }
  updateAppFooter();
}
function paintSelection(kind){
  var box = $(kind === 'apps' ? 'appList' : 'snapList');
  var sel = kind === 'apps' ? S.selApps : S.selSnaps;
  var attr = kind === 'apps' ? 'data-app' : 'data-snap';
  var rows = box.querySelectorAll('.row');
  for(var i=0;i<rows.length;i++){
    var key = rows[i].getAttribute(attr), on = !!sel[key];
    rows[i].classList.toggle('sel', on);
    var cb = rows[i].querySelector('input[type=checkbox]');
    if(cb) cb.checked = on;
  }
  if(kind === 'apps') updateAppFooter(); else updateSnapFooter();
}
function rowClick(kind, ev){
  if(S.suppressClick){ S.suppressClick = false; return; }
  var row = ev.target && ev.target.closest ? ev.target.closest('.row') : null;
  if(!row) return;
  var isApps = kind === 'apps';
  var key = row.getAttribute(isApps ? 'data-app' : 'data-snap');
  var isCheckbox = ev.target && ev.target.tagName === 'INPUT';
  var sel = isApps ? S.selApps : S.selSnaps;
  var list = isApps ? visibleApps() : visibleSnaps();
  var keyFn = isApps ? appKey : snapKey;
  var anchor = isApps ? S.anchorApps : S.anchorSnaps;
  if(ev.shiftKey && anchor){
    var ia = -1, ib = -1;
    for(var i=0;i<list.length;i++){ var kk = keyFn(list[i]); if(kk === anchor) ia = i; if(kk === key) ib = i; }
    if(ia >= 0 && ib >= 0){
      if(!(ev.ctrlKey || ev.metaKey)){
        for(var k0 in sel){ if(Object.prototype.hasOwnProperty.call(sel,k0)) sel[k0] = false; }
      }
      var lo = Math.min(ia, ib), hi = Math.max(ia, ib);
      for(var j=lo;j<=hi;j++){ sel[keyFn(list[j])] = true; }
    } else { sel[key] = !sel[key]; }
  } else if(ev.ctrlKey || ev.metaKey || isCheckbox){
    sel[key] = !sel[key];
    if(isApps) S.anchorApps = key; else S.anchorSnaps = key;
  } else {
    for(var k1 in sel){ if(Object.prototype.hasOwnProperty.call(sel,k1)) sel[k1] = false; }
    sel[key] = true;
    if(isApps) S.anchorApps = key; else S.anchorSnaps = key;
  }
  paintSelection(kind);
}
function beginMarquee(kind, ev){
  if(ev.button !== 0) return;
  if(ev.target && (ev.target.tagName === 'INPUT' || ev.target.tagName === 'BUTTON' || (ev.target.closest && ev.target.closest('button')))) return;
  var box = $(kind === 'apps' ? 'appList' : 'snapList');
  var src = kind === 'apps' ? S.selApps : S.selSnaps;
  var base = {};
  for(var k in src){ if(Object.prototype.hasOwnProperty.call(src,k)) base[k] = src[k]; }
  S.drag = { kind: kind, box: box, x0: ev.clientX, y0: ev.clientY, ctrl: ev.ctrlKey || ev.metaKey, moved: false, base: base };
  window.addEventListener('mousemove', onMarqueeMove);
  window.addEventListener('mouseup', onMarqueeUp);
}
function marqueeBounds(d, x, y){
  return { left: Math.min(d.x0, x), top: Math.min(d.y0, y), right: Math.max(d.x0, x), bottom: Math.max(d.y0, y) };
}
function applyMarquee(d, bounds){
  var kind = d.kind, box = d.box;
  var sel = {};
  if(d.ctrl){ for(var bk in d.base){ if(Object.prototype.hasOwnProperty.call(d.base,bk) && d.base[bk]) sel[bk] = true; } }
  var attr = kind === 'apps' ? 'data-app' : 'data-snap';
  var rows = box.querySelectorAll('.row');
  for(var i=0;i<rows.length;i++){
    var r = rows[i].getBoundingClientRect();
    var hit = !(r.right < bounds.left || r.left > bounds.right || r.bottom < bounds.top || r.top > bounds.bottom);
    if(hit){ sel[rows[i].getAttribute(attr)] = true; }
  }
  if(kind === 'apps') S.selApps = sel; else S.selSnaps = sel;
  paintSelection(kind);
}
function onMarqueeMove(ev){
  var d = S.drag; if(!d) return;
  var dx = ev.clientX - d.x0, dy = ev.clientY - d.y0;
  if(!d.moved){
    if(Math.abs(dx) < 5 && Math.abs(dy) < 5) return;
    d.moved = true;
    $('marqueeBox').style.display = 'block';
  }
  var b = marqueeBounds(d, ev.clientX, ev.clientY);
  var mb = $('marqueeBox');
  mb.style.left = b.left + 'px'; mb.style.top = b.top + 'px';
  mb.style.width = (b.right - b.left) + 'px'; mb.style.height = (b.bottom - b.top) + 'px';
  // 靠近列表上下边缘时自动滚动，方便跨屏框选
  var br = d.box.getBoundingClientRect();
  if(ev.clientY < br.top + 26 && d.box.scrollTop > 0) d.box.scrollTop -= 16;
  else if(ev.clientY > br.bottom - 26) d.box.scrollTop += 16;
  applyMarquee(d, b);
  if(ev.preventDefault) ev.preventDefault();
}
function onMarqueeUp(ev){
  var d = S.drag; if(!d) return;
  S.drag = null;
  window.removeEventListener('mousemove', onMarqueeMove);
  window.removeEventListener('mouseup', onMarqueeUp);
  $('marqueeBox').style.display = 'none';
  if(d.moved){
    S.suppressClick = true;
    setTimeout(function(){ S.suppressClick = false; }, 50);
    if(d.kind === 'apps') S.anchorApps = null; else S.anchorSnaps = null;
  } else {
    if(d.kind === 'apps') S.selApps = d.base; else S.selSnaps = d.base;
    paintSelection(d.kind);
  }
}
function loadApps(){
  if(S.busyApps) return;
  S.busyApps = true;
  var b = $('btnLoadApps'); b.disabled = true; b.textContent = '读取中…';
  toast('正在读取手机上的应用…');
  api('GET', '/api/backup/apps?refresh=1', null, 900000).then(function(d){
    S.apps = d.apps || []; S.appsLoaded = true;
    // 清掉已不存在的选择
    var exist = {}; S.apps.forEach(function(a){ exist[appKey(a)] = true; });
    Object.keys(S.selApps).forEach(function(k){ if(!exist[k]) delete S.selApps[k]; });
    renderApps(); refreshDeviceChip(true);
    showHint('已找到 ' + S.apps.length + ' 个应用，勾选后点右下角即可备份到电脑。', 'good');
    toast('已读取 ' + S.apps.length + ' 个应用', 'good');
  }).catch(function(e){
    if(e && e.data && e.data.needRoot){
      showHint('手机上还没有允许 YYsend 使用 root：请打开手机上的 KernelSU，搜索 YYsend，把「超级用户」开关打开，然后点「刷新应用列表」。', 'warn');
    } else {
      showHint((e && e.message) || '读取应用列表失败', 'bad');
    }
    toast(e.message || '读取应用列表失败', 'bad');
  }).then(function(){
    S.busyApps = false; b.disabled = false; b.textContent = '刷新应用列表';
  });
}
function refreshDeviceChip(onlyFromApps){
  if(onlyFromApps){ return; }
  api('GET', '/api/backup/device', null, 30000).then(function(d){
    var ok = !!(d && d.ok !== false && d.installed);
    S.devOk = ok;
    var st = 'ok', text = '手机：已连接', hint = '', hintCls = 'good';
    if(!ok){ st = 'warn'; text = '手机：已连接，但还没安装 YYsend'; hint = '请在手机上安装并打开 YYsend，然后重新连接。'; hintCls = 'warn'; }
    else if(!d.running){ st = 'warn'; text = '手机：已连接，请在手机上打开 YYsend'; hint = '打开手机上的 YYsend，保持数据线连接，这里会自动识别。'; hintCls = 'warn'; }
    else { text = '手机：已连接' + (d.model ? '（' + d.model + '）' : ''); }
    $('cDev').className = 'chip ' + st;
    $('devText').textContent = text;
    if(S._devShown !== text){
      S._devShown = text;
      if(hint){ showHint(hint, hintCls); S._hintKind = 'auto'; }
      else if(S._hintKind === 'auto'){ showHint('', ''); S._hintKind = ''; }
    }
    renderState();
    if(ok && d.running && !S._autoSynced){
      S._autoSynced = true;
      api('POST', '/api/backup/provision', {}, 120000).then(function(){
        if(S._hintKind === 'auto'){ showHint('', ''); S._hintKind = ''; }
        if(!S.appsLoaded && !S.busyApps) loadApps();
      }).catch(function(e){
        if(e && e.data && e.data.needRoot){
          showHint('还需要一步：在手机上打开 KernelSU（超级用户），搜索 YYsend，把「超级用户」开关打开，然后回到电脑点「连接手机」。', 'warn');
          S._hintKind = 'auto';
        } else if(!S.appsLoaded && !S.busyApps){ loadApps(); }
      });
    } else if(ok && d.running && !S.appsLoaded && !S.busyApps){
      loadApps();
    }
  }).catch(function(e){
    S.devOk = false;
    var state = (e && e.data && e.data.state) || '';
    if(state === 'unauthorized'){
      $('cDev').className = 'chip warn';
      $('devText').textContent = '手机：等待你在手机上点「允许」';
      showHint('请在手机屏幕上点「允许 USB 调试」，并保持数据线连接。', 'warn');
    } else {
      $('cDev').className = 'chip err';
      $('devText').textContent = '手机：未连接';
      showHint('没有检测到手机。请用 USB 数据线把手机连到电脑，并在手机上打开 YYsend。', 'bad');
    }
    S._hintKind = 'auto'; S._devShown = '';
    renderState();
  });
}
function provision(){
  var b = $('btnPrep');
  if(b.disabled) return;
  b.disabled = true; b.textContent = '正在连接…';
  showHint('正在连接手机，请保持数据线连接…', 'warn');
  S._hintKind = 'auto';
  api('POST', '/api/backup/provision', {}, 600000).then(function(d){
    b.disabled = false; b.textContent = '连接手机';
    showHint('', ''); S._hintKind = '';
    toast('手机已连接', 'good');
    S._clientTouched = false;
    S._autoSynced = true;
    refreshState(); refreshDeviceChip(false);
    loadApps();
  }).catch(function(e){
    b.disabled = false; b.textContent = '连接手机';
    if(e && e.data && e.data.needRoot){
      showHint('还需要一步：在手机上打开 KernelSU（超级用户），搜索 YYsend，把「超级用户」开关打开，然后回到电脑点「连接手机」。', 'warn');
    } else {
      showHint((e && e.message) || '连接失败，请检查数据线后重试。', 'bad');
    }
    S._hintKind = 'auto';
    toast((e && e.message) || '连接失败', 'bad');
    refreshDeviceChip(false);
  });
}
$('appList').addEventListener('click', function(ev){ rowClick('apps', ev); });
$('appList').addEventListener('mousedown', function(ev){ beginMarquee('apps', ev); });
$('appSearch').addEventListener('input', function(){ S.appQuery = this.value; renderApps(); });
$('btnSelAll').addEventListener('click', function(){
  visibleApps().forEach(function(a){ S.selApps[appKey(a)] = true; });
  S.anchorApps = null;
  paintSelection('apps');
});
$('btnSelInv').addEventListener('click', function(){
  visibleApps().forEach(function(a){ var k = appKey(a); S.selApps[k] = !S.selApps[k]; });
  paintSelection('apps');
});
$('btnSelNone').addEventListener('click', function(){ S.selApps = {}; S.anchorApps = null; paintSelection('apps'); });
$('btnLoadApps').addEventListener('click', loadApps);

// ---------- snapshots ----------
function snapKey(g){ return g.packageName + '|' + g.userId + '|' + g.timestamp; }
function visibleSnaps(){
  var q = S.snapQuery.trim().toLowerCase();
  return S.snaps.filter(function(g){
    if(!q) return true;
    return (g.label || '').toLowerCase().indexOf(q) >= 0 || (g.packageName || '').toLowerCase().indexOf(q) >= 0;
  });
}
function renderSnaps(){
  var box = $('snapList');
  if(!S.snapsLoaded){
    box.innerHTML = '<div class="empty">点「刷新列表」查看电脑上的备份</div>';
  } else {
    var list = visibleSnaps();
    if(!list.length){
      box.innerHTML = '<div class="empty">' + (S.snaps.length ? '没有匹配的备份' : '电脑上还没有备份<br>先到「备份到电脑」页备份一次') + '</div>';
    } else {
      var h = '';
      for(var i=0;i<list.length;i++){
        var g = list[i], k = snapKey(g), on = !!S.selSnaps[k];
        var t2 = g.packageName + ' · ' + fmtTime(g.timestamp) + (g.appVersion ? ' · v' + g.appVersion : '');
        h += '<div class="row' + (on ? ' sel' : '') + '" data-snap="' + esc(k) + '">' +
          '<input type="checkbox" ' + (on ? 'checked' : '') + '>' +
          iconHtml(g) +
          '<div class="meta"><div class="t1">' + esc(g.label || g.packageName) + (g.note ? ' <span style="color:#7f8fa4">· ' + esc(g.note) + '</span>' : '') + '</div>' +
          '<div class="t2">' + esc(t2) + '</div></div>' +
          '<button class="delb" data-del="' + esc(k) + '" title="删除这个备份">删除</button>' +
          '<div class="rt">' + fmtBytes(g.sizeBytes) + '<br>' + esc((g.types || []).length ? (g.types || []).map(typeName).join('、') : (g.snapshotCount + ' 个快照')) + '</div></div>';
      }
      box.innerHTML = h;
    }
  }
  updateSnapFooter();
}
function deleteBackupByKey(k){
  var g = null;
  for(var i=0;i<S.snaps.length;i++){ if(snapKey(S.snaps[i]) === k){ g = S.snaps[i]; break; } }
  if(!g) return;
  if(!confirm('确定删除「' + (g.label || g.packageName) + '」在 ' + fmtTime(g.timestamp) + ' 的备份吗？\n删除后电脑上的备份文件会一起移除，无法恢复。')) return;
  api('POST', '/api/backup/snapshots/delete', { packageName: g.packageName, timestamp: g.timestamp }, 120000).then(function(){
    delete S.selSnaps[k];
    S.snaps = S.snaps.filter(function(x){ return snapKey(x) !== k; });
    renderSnaps();
    toast('已删除备份', 'good');
  }).catch(function(e){
    toast((e && e.message) || '删除失败', 'bad');
  });
}
function loadSnaps(){
  if(S.busySnaps) return;
  S.busySnaps = true;
  var b = $('btnLoadSnaps'); b.disabled = true; b.textContent = '读取中…';
  api('GET', '/api/backup/snapshots', null, 600000).then(function(d){
    S.snaps = d.groups || []; S.snapsLoaded = true;
    renderSnaps();
    toast('找到 ' + S.snaps.length + ' 个备份', 'good');
  }).catch(function(e){
    toast(e.message || '读取电脑备份失败', 'bad');
  }).then(function(){
    S.busySnaps = false; b.disabled = false; b.textContent = '刷新列表';
  });
}
$('snapList').addEventListener('click', function(ev){
  var db = ev.target && ev.target.closest ? ev.target.closest('[data-del]') : null;
  if(db){ ev.stopPropagation(); deleteBackupByKey(db.getAttribute('data-del')); return; }
  rowClick('snaps', ev);
});
$('snapList').addEventListener('mousedown', function(ev){ beginMarquee('snaps', ev); });
$('snapSearch').addEventListener('input', function(){ S.snapQuery = this.value; renderSnaps(); });
$('btnSnapInv').addEventListener('click', function(){
  visibleSnaps().forEach(function(g){ var k = snapKey(g); S.selSnaps[k] = !S.selSnaps[k]; });
  paintSelection('snaps');
});
$('btnSnapNone').addEventListener('click', function(){ S.selSnaps = {}; S.anchorSnaps = null; paintSelection('snaps'); });
$('btnLoadSnaps').addEventListener('click', loadSnaps);

// ---------- job ----------
function jobBox(){ return S.job && S.job.kind === 'restore' ? $('jobRestore') : $('jobBackup'); }
function typeName(t){ return { apk: '应用', user: '应用数据', user_de: '设备数据', data: '额外文件', obb: '游戏资源包', media: '照片视频' }[t] || t; }
function itemPct(it){
  if(it.state === 'DONE' || it.state === 'SKIP') return 1;
  var p = Number(it.progress);
  if(isFinite(p) && p > 0) return Math.max(0, Math.min(1, p));
  return 0;
}
function itemText(it){
  if(it.state === 'ERROR') return '失败' + (it.content ? ' · ' + it.content : '');
  if(it.state === 'DONE') return '完成' + (it.bytes > 0 ? ' · ' + fmtBytes(it.bytes) : '');
  if(it.state === 'SKIP') return '跳过';
  if(it.state === 'IDLE') return '等待';
  var p = Math.round(itemPct(it) * 100);
  if(it.content) return it.content + (p > 0 ? '  (' + p + '%)' : '');
  return p > 0 ? (p + '%') : '进行中';
}
function jobProgressInfo(j){
  if(j.state === 'done') return { pct: 100, detail: '' };
  var active = null, anyActive = null, sum = 0, n = 0, done = 0;
  (j.packages || []).forEach(function(p){
    (p.items || []).forEach(function(it){
      if(it.state === 'PROCESSING' || it.state === 'DOWNLOADING'){
        // 有的小项（如 user 2MB）会停在 DOWNLOADING 100% 等后续处理；总进度优先取尚未完成的那一项
        if(!anyActive || itemPct(it) >= itemPct(anyActive)) anyActive = it;
        if(itemPct(it) < 1 && (!active || itemPct(it) >= itemPct(active))) active = it;
      }
      if(it.state !== 'IDLE'){
        n++; var pr = itemPct(it); sum += pr; if(pr >= 1) done++;
      }
    });
  });
  if(!active) active = anyActive;
  if(active){
    var pr2 = itemPct(active);
    return { pct: Math.round(pr2 * 100), detail: typeName(active.type) + ' ' + Math.round(pr2 * 100) + '%' };
  }
  if(n > 0) return { pct: Math.round(sum / n * 100), detail: done + '/' + n + ' 项' };
  return { pct: 0, detail: j.stage || '' };
}
function labelForPkg(pkg){
  var i;
  for(i = 0; i < S.apps.length; i++){ if(S.apps[i].packageName === pkg) return S.apps[i].label || pkg; }
  for(i = 0; i < S.snaps.length; i++){ if(S.snaps[i].packageName === pkg) return S.snaps[i].label || pkg; }
  return pkg;
}
function hubRateText(j){
  if(j.state !== 'running' || !S._jobBase || !S.state || !S.state.backup) return '';
  var hub = S.state.backup.hub || {};
  var delta = j.kind === 'restore' ? ((hub.bytesOut || 0) - S._jobBase.out) : ((hub.bytesIn || 0) - S._jobBase.in);
  var sp = j.kind === 'restore' ? (S._hbOut || 0) : (S._hbIn || 0);
  return '电脑已' + (j.kind === 'restore' ? '发送 ' : '接收 ') + fmtBytes(Math.max(0, delta)) + (sp > 1024 ? ' · ' + fmtBytes(sp) + '/s' : '');
}
function ensureJobBase(j){
  if(!j || !j.id) return;
  if(S._jobId === j.id) return;
  S._jobId = j.id;
  var hub = (S.state && S.state.backup && S.state.backup.hub) || {};
  S._jobBase = { out: hub.bytesOut || 0, in: hub.bytesIn || 0 };
}
function renderStrip(j){
  var el = $('jobStrip');
  if(!el) return;
  if(!j || !j.kind){ el.className = 'strip'; el.innerHTML = ''; return; }
  // 当前就在任务所属页签时，底部任务卡片已经显示状态，顶部不再重复一条通栏。
  var ownTab = j.kind === 'restore' ? 'restore' : 'backup';
  // 任务结束后也不在顶部常驻已完成条：自己页签里有摘要卡片，历史记录在「备份和恢复的历史」里。
  if(j.state !== 'running' || (S.tab || 'backup') === ownTab){ el.className = 'strip'; el.innerHTML = ''; return; }
  ensureJobBase(j);
  var p = jobProgressInfo(j);
  var label = j.kind === 'restore' ? '恢复' : '备份';
  var failed = jobFailed(j);
  var stateTxt = j.state === 'running' ? (j.stage || '进行中') : ((failed || j.state === 'error') ? '失败' : (j.state === 'done' ? '已完成' : j.state));
  var rate = hubRateText(j);
  el.className = 'strip on' + ((failed || j.state === 'error') ? ' err' : (j.state === 'done' ? ' done' : ''));
  el.innerHTML = '<b>' + label + ' · ' + esc(stateTxt) + '</b>' +
    '<span class="sb"><i style="width:' + p.pct + '%"></i></span>' +
    '<span>' + p.pct + '%' + (p.detail ? ' · ' + esc(p.detail) : '') + '</span>' +
    (rate ? '<span>' + esc(rate) + '</span>' : '') +
    '<span class="sel">查看详情</span>';
  el.onclick = function(){ showTab(j.kind === 'restore' ? 'restore' : 'backup'); S.jobOpen = j.id; renderJob(); };
}
function renderJob(){
  var j = S.job;
  ['jobBackup', 'jobRestore'].forEach(function(id){ $(id).hidden = true; });
  if(!j || !j.kind){ renderStrip(null); renderApps(); renderSnaps(); return; }
  ensureJobBase(j);
  renderStrip(j);
  var box = jobBox();
  box.hidden = false;
  var running = j.state === 'running';
  var failed = jobFailed(j);
  var title = j.kind === 'restore' ? '恢复' : '备份';
  var stateTxt = running ? '进行中' : (((failed || j.state === 'error')) ? '失败' : (j.state === 'done' ? '已完成' : j.state));
  var cls = ((failed || j.state === 'error') ? ' err' : (j.state === 'done' ? ' done' : ''));
  // 已完成/失败的任务默认收成一行摘要，不挤占应用列表；需要时点「查看详情」展开。
  if(!running && S.jobOpen !== j.id){
    box.className = 'job compact' + cls;
    box.innerHTML = '<div class="jh"><b>' + title + (failed ? ' · 未完成' : ' · 已完成') + '</b><span class="st">' + esc(stateTxt) + '</span><span class="sp"></span>' +
      '<button class="btn sm" id="btnJobOpen">查看详情</button><button class="btn sm ghost" id="btnJobClose">关闭</button></div>' +
      '<div class="msg" id="jobMsg"></div>';
    $('jobMsg').textContent = failed ? jobErrorText(j) : (j.kind === 'restore' ? '已恢复到手机' : '已备份到电脑');
    $('btnJobOpen').onclick = function(){ S.jobOpen = j.id; renderJob(); };
    $('btnJobClose').onclick = function(){ S.closedJobId = j.id || -1; S.job = null; renderJob(); };
    renderApps(); renderSnaps();
    return;
  }
  box.className = 'job' + cls;
  var p = jobProgressInfo(j);
  var cnt = '';
  if(j.task && j.task.totalCount > 0){
    cnt = ' · ' + ((j.task.successCount || 0) + (j.task.failureCount || 0)) + '/' + j.task.totalCount + ' 个应用';
    if(j.task.failureCount > 0) cnt += '（失败 ' + j.task.failureCount + '）';
  }
  var h = '<div class="jh"><b>' + title + ' · ' + esc(j.stage || '') + '</b><span class="st">' + esc(stateTxt) + cnt + '</span><span class="sp"></span>' +
    (running ? '<button class="btn sm bad" id="btnJobCancel">取消</button>' : '<button class="btn sm ghost" id="btnJobFold">收起</button><button class="btn sm ghost" id="btnJobClose">关闭</button>') + '</div>' +
    '<div class="bar2"><i style="width:' + p.pct + '%"></i></div>' +
    '<div class="msg" id="jobMsg"></div>';
  // 逐应用 × 逐数据类型进度（APK / 应用数据 / 设备数据 / 数据文件 / OBB / 媒体）
  (j.packages || []).forEach(function(pk){
    if(!pk || !pk.items) return;
    h += '<div class="pkg"><div class="ph"><b>' + esc(labelForPkg(pk.packageName)) + '</b><span class="st">' + esc(pk.packageName) + '</span><span class="sp"></span><span class="st">' + esc(pk.state || '') + '</span></div>';
    var items = pk.items.filter(function(it){ return it.state !== 'IDLE' || itemPct(it) > 0; });
    if(!items.length) items = pk.items;
    items.forEach(function(it){
      var pct = Math.round(itemPct(it) * 100);
      var cls = it.state === 'ERROR' ? ' err' : ((it.state === 'DONE' || it.state === 'SKIP') ? ' done' : (it.state === 'IDLE' ? ' idle' : ''));
      var tip = it.log ? (' title="' + esc(it.log) + '"') : '';
      h += '<div class="ptype' + cls + '"' + tip + '><span class="nm">' + esc(typeName(it.type)) + '</span><span class="pb"><i style="width:' + pct + '%"></i></span><span class="pc">' + esc(itemText(it)) + '</span></div>';
    });
    h += '</div>';
  });
  var stages = '';
  if(j.stages && j.stages.length){
    var last = j.stages.slice(-8);
    stages = '<div class="stages">' + last.map(function(s){
      var line = esc(s.title || '');
      if(s.content) line += ' · ' + esc(s.content);
      if(s.state && s.state !== 'PROCESSING' && s.state !== 'IDLE') line += ' [' + esc(s.state) + ']';
      return line;
    }).join('<br>') + '</div>';
  }
  box.innerHTML = h + stages;
  var msg = '';
  if(failed || j.state === 'error'){ msg = jobErrorText(j); }
  else if(j.state === 'done'){ msg = j.kind === 'restore' ? '恢复完成，可以打开应用看看了' : '备份完成，已保存到电脑'; }
  else {
    var rate = hubRateText(j);
    msg = (p.detail ? '当前：' + p.detail : '') + (rate ? (p.detail ? ' · ' : '') + rate : '');
  }
  $('jobMsg').textContent = msg;
  var bc = $('btnJobCancel'); if(bc){ bc.onclick = function(){ api('POST', '/api/backup/cancel', {}, 30000).then(function(){ toast('已请求取消'); }).catch(function(e){ toast(e.message, 'bad'); }); }; }
  var cl = $('btnJobClose'); if(cl){ cl.onclick = function(){ j.closedByUser = true; S.closedJobId = j.id || -1; S.job = null; renderJob(); }; }
  var fd = $('btnJobFold'); if(fd){ fd.onclick = function(){ S.jobOpen = false; renderJob(); }; }
  renderApps(); renderSnaps();
}
function jobFailed(j){
  if(!j) return false;
  if(j.state === 'error') return true;
  if(j.task && (j.task.failureCount || 0) > 0) return true;
  var bad = false;
  (j.packages || []).forEach(function(p){ (p.items || []).forEach(function(it){ if(it.state === 'ERROR') bad = true; }); });
  return bad;
}
function jobErrorText(j){
  var parts = [];
  if(j.error) parts.push(j.error);
  (j.packages || []).forEach(function(p){
    (p.items || []).forEach(function(it){
      if(it.state === 'ERROR' && it.log){
        var s = typeName(it.type) + '：' + it.log;
        if(parts.indexOf(s) < 0) parts.push(s);
      }
    });
  });
  return parts.join('\n') || '任务失败';
}
function setJob(j){
  S.job = j;
  renderJob();
}
function pollJob(){
  clearTimeout(S.jobTimer);
  api('GET', '/api/backup/job', null, 20000).then(function(d){
    if(d.active === false && !S.job){ return; }
    if(d.kind){
      var was = S.job && S.job.state;
      S.job = d;
      renderJob();
      if(d.state === 'running'){ S.jobTimer = setTimeout(pollJob, 1200); }
      else if(was !== d.state && (d.state === 'done' || d.state === 'error')){
        toast(d.state === 'done' ? (d.kind === 'restore' ? '恢复完成' : '备份完成') : ('任务失败：' + (d.error || '')), d.state === 'done' ? 'good' : 'bad');
      }
    }
  }).catch(function(){ S.jobTimer = setTimeout(pollJob, 2500); });
}
function startJobPolling(){ clearTimeout(S.jobTimer); S.jobTimer = setTimeout(pollJob, 600); }
// 没有在本地跟踪任务时，后台每轮状态刷新都会探测一次当前任务（别人/别处启动的任务也能自动显示出来）
function autoDiscoverJob(){
  if(S.job || S._discBusy) return;
  S._discBusy = true;
  api('GET', '/api/backup/job', null, 12000).then(function(d){
    S._discBusy = false;
    if(d && d.kind && d.id !== S.closedJobId){
      S.job = d; renderJob();
      if(d.state === 'running') startJobPolling();
    }
  }).catch(function(){ S._discBusy = false; });
}

// ---------- start actions ----------
$('btnStartBackup').addEventListener('click', function(){
  var pkgs = S.apps.filter(function(a){ return S.selApps[appKey(a)]; }).map(function(a){ return a.packageName; });
  pkgs = pkgs.filter(function(v, i, a){ return a.indexOf(v) === i; });
  if(!pkgs.length) return;
  if(!confirm('把所选的 ' + pkgs.length + ' 个应用备份到电脑？备份时请保持手机连接并解锁。')) return;
  var b = this; b.disabled = true; b.textContent = '正在启动…';
  api('POST', '/api/backup/start', { packages: pkgs }, 120000).then(function(d){
    toast('备份任务已启动', 'good');
    S.job = d.job || { kind: 'backup', state: 'running', stage: '启动中' };
    renderJob(); startJobPolling();
  }).catch(function(e){
    toast(e.message || '启动备份失败', 'bad');
  }).then(function(){ renderApps(); });
});
$('btnStartRestore').addEventListener('click', function(){
  var targets = S.snaps.filter(function(g){ return S.selSnaps[snapKey(g)]; }).map(function(g){
    return { packageName: g.packageName, userId: g.userId, timestamp: g.timestamp };
  });
  if(!targets.length) return;
  if(!confirm('把所选的 ' + targets.length + ' 个应用恢复到手机？这会覆盖它们当前的数据，恢复时请保持手机连接并解锁。')) return;
  var b = this; b.disabled = true; b.textContent = '正在启动…';
  api('POST', '/api/backup/restore', { targets: targets }, 120000).then(function(d){
    toast('恢复任务已启动', 'good');
    S.job = d.job || { kind: 'restore', state: 'running', stage: '启动中' };
    renderJob(); startJobPolling();
  }).catch(function(e){
    toast(e.message || '启动恢复失败', 'bad');
  }).then(function(){ renderSnaps(); });
});

// ---------- settings ----------
function renderSettingsStatus(){
  var hub = S.hub || {};
  var st = hub.running ? ('运行中 · 端口 ' + hub.port + ' · 已处理 ' + (hub.requests || 0) + ' 次请求') : (hub.error ? ('启动失败：' + hub.error) : '未开启');
  $('hubStateText').textContent = st;
  var urls = hub.urls || [];
  $('hubUrls').innerHTML = urls.map(function(u){
    return '<li><span class="mono">' + esc(u) + '</span> <button class="copy" data-copy="' + esc(u) + '">复制</button></li>';
  }).join('') || '<li>—</li>';
  $('hubLast').textContent = hub.lastAt ? ('最近请求 ' + fmtTime(hub.lastAt) + ' · ' + (hub.lastMethod || '') + ' ' + (hub.lastPath || '') + ' → ' + (hub.lastStatus || '')) : '';
  var cl = S.client || {};
  var rd = S.repoData || {}; var rn = '';
  (rd.repos || []).forEach(function(x){ if(x.active) rn = x.name; });
  $('pairHint').innerHTML = '手机连接电脑后会自动完成设置。当前电脑地址：<span class="mono">' + esc(S.endpoint || '—') + '</span>' +
    (cl.endpoint ? '（手动指定）' : '') + '<br>备份文件保存在当前使用的仓库' + (rn ? ('「' + esc(rn) + '」') : '') + '里，其中的数据没有加密，请注意不要分享给别人。';
}
function fillSettings(){
  if(!S.hub) return;
  var hub = S.hub;
  $('hubEnabled').checked = !!hub.enabled;
  $('hubPort').value = hub.port || 42995;
  $('hubDir').value = S.repoBase || hub.dir || '';
  $('hubUser').value = hub.user || '';
  $('hubPass').value = (S.state && S.state.config && S.state.config.backupRepo) ? (S.state.config.backupRepo.password || '') : '';
  var cl = S.client || {};
  $('cliEndpoint').value = cl.endpoint || '';
  $('cliCloudName').value = cl.cloudName || '';
  $('cliRemote').value = cl.remote || '';
  $('cliResticPass').value = cl.resticPassword || '';
  $('cliLocalPort').value = cl.localPort || 42971;
  $('cliUseUSB').checked = !!cl.useWifi;
  $('cliUsbPort').value = cl.usbPort || 42994;
  renderSettingsStatus();
  loadRepos();
}
function loadRepos(){
  api('GET', '/api/backup/repos', null, 15000).then(function(d){
    S._repoLoadAt = Date.now();
    S.repoData = d; S.repoBase = d.base || ''; S.repoActive = d.active || '';
    if($('hubDir')) $('hubDir').value = S.repoBase || '';
    renderRepos();
    renderSettingsStatus();
  }).catch(function(e){
    var h = $('repoHint'); if(h) h.textContent = '读取仓库失败：' + ((e && e.message) || '未知错误');
  });
}
function renderRepos(){
  var d = S.repoData || {}; var list = d.repos || []; var box = $('repoList'); if(!box) return;
  if($('repoCount')) $('repoCount').textContent = '当前文件夹共有 ' + list.length + ' 个仓库 · ' + (d.base || '');
  var h = '';
  for(var i = 0; i < list.length; i++){
    var r = list[i];
    h += '<div class="repocard' + (r.active ? ' on' : '') + '" data-repo-dir="' + esc(r.dir || '') + '" title="' + (r.active ? '当前正在使用' : '点击切换到该仓库') + '">' +
      '<div class="rn">' + esc(r.name || '仓库') + (r.active ? ' <span class="rb">正在使用</span>' : '') + '</div>' +
      '<div class="rp">' + esc(r.dir || '') + '</div>' +
      '<div class="rm">' + (r.backupCount || 0) + ' 个备份' + (r.sizeBytes ? ' · ' + fmtBytes(r.sizeBytes) : '') + '</div>' +
      (r.isDefault ? '' : ('<div class="racts"><button class="btn sm ghost" data-repo-act="rename" data-repo-dir="' + esc(r.dir || '') + '">重命名</button>' +
        '<button class="btn sm bad" data-repo-act="delete" data-repo-dir="' + esc(r.dir || '') + '">删除</button></div>')) + '</div>';
  }
  box.innerHTML = h || '<div class="hint">还没有仓库，点右上角「＋ 新增仓库」创建一个</div>';
  if($('repoHint')) $('repoHint').textContent = '点击卡片切换仓库；备份和恢复到手机都会使用标着「正在使用」的仓库。';
}
function resetRepoSnapshots(){
  S.snaps = []; S.snapsLoaded = false; S.selSnaps = {}; S.anchorSnaps = null; renderSnaps();
  if(S.tab === 'restore'){ loadSnaps(); }
}
$('repoList').addEventListener('click', function(ev){
  var act = ev.target && ev.target.closest ? ev.target.closest('[data-repo-act]') : null;
  if(act){
    ev.stopPropagation();
    var actDir = act.getAttribute('data-repo-dir');
    if(act.getAttribute('data-repo-act') === 'rename'){ renameRepo(actDir); }
    else { deleteRepo(actDir); }
    return;
  }
  var card = ev.target && ev.target.closest ? ev.target.closest('.repocard') : null;
  if(!card) return;
  var dir = card.getAttribute('data-repo-dir');
  if(!dir || dir === S.repoActive) return;
  api('POST', '/api/backup/repos/select', { dir: dir }, 30000).then(function(d){
    S.repoData = d; S.repoActive = d.active || ''; S.repoBase = d.base || S.repoBase;
    renderRepos(); renderSettingsStatus();
    var nm = (d.repos || []).filter(function(x){ return x.active; }).map(function(x){ return x.name; })[0] || '';
    toast('已切换到「' + nm + '」，之后的备份和恢复都使用它', 'good');
    resetRepoSnapshots(); refreshState();
  }).catch(function(e){ toast((e && e.message) || '切换仓库失败', 'bad'); });
});
function repoByDir(dir){
  var list = (S.repoData && S.repoData.repos) || [];
  for(var i = 0; i < list.length; i++){ if(list[i].dir === dir) return list[i]; }
  return null;
}
function applyRepoResult(d){
  S.repoData = d; S.repoActive = d.active || ''; S.repoBase = d.base || S.repoBase;
  if($('hubDir')) $('hubDir').value = S.repoBase || '';
  renderRepos(); renderSettingsStatus();
}
function renameRepo(dir){
  var r = repoByDir(dir); if(!r) return;
  var name = prompt('给仓库「' + r.name + '」起个新名字：', r.name);
  if(name === null) return;
  name = name.trim();
  if(!name || name === r.name) return;
  api('POST', '/api/backup/repos/rename', { dir: dir, newName: name }, 30000).then(function(d){
    applyRepoResult(d);
    toast('已重命名为「' + name + '」', 'good');
    refreshState();
  }).catch(function(e){ toast((e && e.message) || '重命名失败', 'bad'); });
}
function deleteRepo(dir){
  var r = repoByDir(dir); if(!r) return;
  if(!confirm('确定删除仓库「' + r.name + '」吗？\n其中 ' + (r.backupCount || 0) + ' 个备份会一起从电脑上永久删除，无法恢复。')) return;
  api('POST', '/api/backup/repos/delete', { dir: dir }, 600000).then(function(d){
    applyRepoResult(d);
    toast('已删除仓库「' + r.name + '」', 'good');
    resetRepoSnapshots(); refreshState();
  }).catch(function(e){ toast((e && e.message) || '删除仓库失败', 'bad'); });
}
$('btnNewRepo').addEventListener('click', function(){
  var name = prompt('新仓库名称（留空自动命名，例如：备用仓库）：', '');
  if(name === null) return;
  api('POST', '/api/backup/repos/new', { name: name }, 30000).then(function(d){
    S.repoData = d; S.repoActive = d.active || ''; S.repoBase = d.base || S.repoBase;
    renderRepos(); renderSettingsStatus();
    toast('已创建' + (d.created ? ('「' + d.created + '」') : '新仓库') + '并切换到它', 'good');
    resetRepoSnapshots(); refreshState();
  }).catch(function(e){ toast((e && e.message) || '新增仓库失败', 'bad'); });
});
$('hubUrls').addEventListener('click', function(ev){
  var c = ev.target && ev.target.getAttribute ? ev.target.getAttribute('data-copy') : null;
  if(c) copyText(c);
});
$('btnCopyHubPass').addEventListener('click', function(){ copyText($('hubPass').value); });
$('btnCopyRestic').addEventListener('click', function(){ copyText($('cliResticPass').value); });
$('btnHubPick').addEventListener('click', function(){
  api('POST', '/api/backup/hub/pick-dir', {}, 120000).then(function(d){
    if(d.path) $('hubDir').value = d.path;
  }).catch(function(e){ toast(e.message, 'bad'); });
});
$('btnHubOpen').addEventListener('click', function(){
  api('POST', '/api/backup/hub/open', {}, 15000).then(function(){ toast('已打开备份目录', 'good'); }).catch(function(e){ toast(e.message, 'bad'); });
});
$('btnSaveHub').addEventListener('click', function(){
  var b = this; b.disabled = true;
  var body = {
    enabled: $('hubEnabled').checked,
    port: parseInt($('hubPort').value, 10) || 42995,
    dir: $('hubDir').value.trim(),
    user: $('hubUser').value.trim(),
    password: $('hubPass').value
  };
  api('POST', '/api/backup/hub', body, 20000).then(function(d){
    toast(d.status && d.status.running ? '备份仓库已保存并运行' : '已保存', d.status && d.status.running ? 'good' : '');
    // 仓库根文件夹可能变了：清掉旧备份列表缓存并重新读取仓库
    S.snaps = []; S.snapsLoaded = false; S.selSnaps = {}; renderSnaps();
    if(S.tab === 'restore'){ loadSnaps(); }
    return refreshState();
  }).catch(function(e){ toast(e.message || '保存失败', 'bad'); refreshState(); }).then(function(){ b.disabled = false; fillSettings(); });
});
$('btnSaveClient').addEventListener('click', function(){
  var body = {
    endpoint: $('cliEndpoint').value.trim(),
    cloudName: $('cliCloudName').value.trim(),
    remote: $('cliRemote').value.trim(),
    resticPassword: $('cliResticPass').value.trim(),
    localPort: parseInt($('cliLocalPort').value, 10) || 42971,
    useWifi: $('cliUseUSB').checked,
    usbPort: parseInt($('cliUsbPort').value, 10) || 42994
  };
  api('POST', '/api/backup/client', body, 20000).then(function(d){
    S.client = d.client; S.endpoint = d.endpoint;
    toast('配对设置已保存；刷新应用/备份列表后按新通道连接', 'good'); renderSettingsStatus(); refreshState();
  }).catch(function(e){ toast(e.message || '保存失败', 'bad'); });
});
$('btnUseAuto').addEventListener('click', function(){ $('cliEndpoint').value = ''; });
$('btnPrep').addEventListener('click', provision);
$('btnRefreshAll').addEventListener('click', function(){ refreshState(); refreshDeviceChip(false); toast('已刷新'); });
$('btnOpenHub').addEventListener('click', function(){
  api('POST', '/api/backup/hub/open', {}, 15000).then(function(){
    toast('已打开备份文件夹', 'good');
  }).catch(function(e){
    toast((e && e.message) || '打开失败', 'bad');
  });
});

// ---------- 备份/恢复历史 ----------
function loadBackupHistory(){
  api('GET', '/api/backup/history', null, 20000).then(function(d){
    S.history = d.items || [];
    renderHistory();
  }).catch(function(e){
    var box = $('historyList');
    if(box) box.innerHTML = '<div class="empty">读取历史失败：' + esc((e && e.message) || '未知错误') + '</div>';
  });
}
function renderHistory(){
  var box = $('historyList'); if(!box) return;
  var list = S.history || [];
  if(!list.length){
    box.innerHTML = '<div class="empty">还没有备份或恢复记录<br>完成一次备份或恢复后，这里会显示记录</div>';
    return;
  }
  var h = '';
  for(var i=0;i<list.length;i++){
    var r = list[i], ok = r.state === 'done', canceled = r.state === 'canceled';
    var st = ok ? '成功' : (canceled ? '已取消' : '失败');
    var names = (r.packages || []).map(function(p){ return p.label || p.packageName; }).join('、') || '—';
    var bits = [fmtTime(r.startedAt), (r.kind === 'restore' ? '恢复到手机' : '备份到电脑'), st];
    if(r.totalBytes > 0) bits.push(fmtBytes(r.totalBytes));
    var line = bits.join(' · ');
    if(r.error) line += ' · ' + r.error;
    h += '<div class="row histrow ' + (ok ? 'ok' : 'bad') + '">' +
      '<span class="hkind ' + (r.kind === 'restore' ? 'rest' : 'bak') + '">' + (r.kind === 'restore' ? '恢复' : '备份') + '</span>' +
      '<div class="meta"><div class="t1">' + esc(names) + '</div><div class="t2">' + esc(line) + '</div></div></div>';
  }
  box.innerHTML = h;
}
$('btnLoadHistory').addEventListener('click', loadBackupHistory);

// ---------- init ----------
refreshState().then(function(){ fillSettings(); refreshDeviceChip(false); });
// 顶部按钮/父窗口切换备份页签
window.addEventListener('message', function(ev){
  var d = ev.data || {};
  if(d.type === 'yy-tab' && d.tab){
    showTab(d.tab);
  }
});
window.addEventListener('focus', function(){ if(S.tab === 'settings') loadRepos(); });
renderApps(); renderSnaps();
// 打开页面时如果已有进行中的任务，接着显示
api('GET', '/api/backup/job', null, 12000).then(function(d){
  if(d && d.kind){ S.job = d; renderJob(); if(d.state === 'running') startJobPolling(); }
}).catch(function(){});
})();
</script>
</body>
</html>
`
