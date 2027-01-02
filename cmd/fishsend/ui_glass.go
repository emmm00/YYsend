package main

// 界面（WebView2 版）。
//
// 布局只有两块：左边「设备」，右边「发送」。选好设备、把文件拖进来，点发送。
// 传输一开始，整个窗口换成传输视图（大号速度、进度、曲线）。接收状态、传输记录、
// 设置收在右上角三个按钮拉出来的侧栏里。
//
// 硬约束（改这份文件前先看）：
//  1. 整个 HTML 是 Go 的 raw string，**不能出现反引号**，JS 里别用模板字符串。
//  2. 标题栏是自绘的，拖动 / 最小化 / 最大化 / 关闭全部靠 postMessage 交给 Go。
//  3. 页面必须暴露 window.addPaths(paths) 和 toast(msg, kind) —— Go 侧拖放
//     回调就是直接 eval 这两个函数（gui_webview2_windows.go）。
//  4. 不用 -webkit-app-region 拖窗口（WebView2 不认），拖动走 dragstart/dragmove/dragend。
//  5. 轮询每 700ms 会重画列表。所有 innerHTML 写入都必须走 setHTML()，内容没变就不动
//     DOM —— 否则入场动画会每 700ms 重播一次，hover 和滚动位置也会被重置。

const indexGlassHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>YYsend · 局域网极速传输</title>
<style>
:root{
  --tb:54px;
  --bg:#090C11;
  --panel:#0E131A;
  --raise:#151C26;
  --hover:#1C2430;
  --line:rgba(255,255,255,.07);
  --line2:rgba(255,255,255,.13);
  --ink:#EDF2F8; --ink2:#B4BFCE; --ink3:#7C8898; --ink4:#566172;
  --acc:#2DD4BF; --accHi:#5EEAD4; --accInk:#032A27;
  --acc-rgb:45,212,191;
  --accDim:rgba(var(--acc-rgb),.13); --accLine:rgba(var(--acc-rgb),.38);
  --info:#60A5FA; --info-rgb:96,165,250; --infoDim:rgba(var(--info-rgb),.14);
  --warn:#FBBF24; --bad:#FB7185;
  --r:22px; --r2:16px; --r3:12px;
  --ease:cubic-bezier(.2,.8,.2,1);
}
/* 五套主题与 Android FishThemes 保持同一组 id / 名称 / 色值。
   每套都只换色相与冷暖，暗底 + 单一强调色的层级关系不变。 */
body[data-theme="violet"]{
  --bg:#0B0817;--panel:#120E21;--raise:#1B1531;--hover:#241C3C;
  --line:rgba(255,255,255,.075);--line2:rgba(255,255,255,.14);
  --ink:#F3EEFF;--ink2:#C4B5D9;--ink3:#8B7BA8;--ink4:#62537E;
  --acc:#B794F6;--accHi:#D8B4FE;--accInk:#1A0F35;--acc-rgb:183,148,246;
  --accDim:rgba(183,148,246,.14);--accLine:rgba(183,148,246,.40);
  --info:#93C5FD;--info-rgb:147,197,253;--infoDim:rgba(147,197,253,.14);
}
body[data-theme="ember"]{
  --bg:#0F0908;--panel:#1A100D;--raise:#261711;--hover:#321E16;
  --line:rgba(255,255,255,.075);--line2:rgba(255,255,255,.14);
  --ink:#FFF1E8;--ink2:#E0C4B6;--ink3:#A68A7A;--ink4:#70574A;
  --acc:#FB923C;--accHi:#FDBA74;--accInk:#2A1406;--acc-rgb:251,146,60;
  --accDim:rgba(251,146,60,.14);--accLine:rgba(251,146,60,.40);
  --info:#FDB88B;--info-rgb:253,184,139;--infoDim:rgba(253,184,139,.14);
}
body[data-theme="forest"]{
  --bg:#04110D;--panel:#081713;--raise:#0E241D;--hover:#143026;
  --line:rgba(255,255,255,.075);--line2:rgba(255,255,255,.14);
  --ink:#ECFDF5;--ink2:#B7D6C9;--ink3:#78998A;--ink4:#4F6B5F;
  --acc:#6EE7B7;--accHi:#A7F3D0;--accInk:#03251A;--acc-rgb:110,231,183;
  --accDim:rgba(110,231,183,.13);--accLine:rgba(110,231,183,.38);
  --info:#86EFAC;--info-rgb:134,239,172;--infoDim:rgba(134,239,172,.14);
}
body[data-theme="graphite"]{
  --bg:#080A0F;--panel:#10151F;--raise:#191F2D;--hover:#232C3D;
  --line:rgba(255,255,255,.08);--line2:rgba(255,255,255,.14);
  --ink:#F1F5F9;--ink2:#C1CCDA;--ink3:#8794A7;--ink4:#586578;
  --acc:#A5B4FC;--accHi:#C7D2FE;--accInk:#10152A;--acc-rgb:165,180,252;
  --accDim:rgba(165,180,252,.14);--accLine:rgba(165,180,252,.40);
  --info:#93C5FD;--info-rgb:147,197,253;--infoDim:rgba(147,197,253,.14);
}
*{box-sizing:border-box;margin:0;padding:0}
html,body{height:100%;overflow:hidden}
body{
  background:var(--bg);color:var(--ink);
  font-family:"Segoe UI Variable Text","Segoe UI","Microsoft YaHei UI",system-ui,sans-serif;
  font-size:15px;line-height:1.55;
  -webkit-font-smoothing:antialiased;
  user-select:none;cursor:default;
}
.mono{font-family:"Cascadia Mono",Consolas,"Courier New",monospace}
button{font:inherit;color:inherit;background:none;border:0;cursor:pointer}
input,select,textarea{font:inherit;color:inherit}
svg{display:block}
::-webkit-scrollbar{width:10px;height:10px}
::-webkit-scrollbar-thumb{background:rgba(255,255,255,.13);border-radius:10px;border:3px solid transparent;background-clip:padding-box}
::-webkit-scrollbar-thumb:hover{background:rgba(255,255,255,.22);border:3px solid transparent;background-clip:padding-box}
::-webkit-scrollbar-track{background:transparent}
.sp{flex:1}

@keyframes rise{from{opacity:0;transform:translateY(12px)}to{opacity:1;transform:none}}
@keyframes fade{from{opacity:0}to{opacity:1}}
@keyframes pop{from{opacity:0;transform:scale(.965) translateY(8px)}to{opacity:1;transform:none}}
@keyframes beat{0%,100%{opacity:1;transform:scale(1)}50%{opacity:.4;transform:scale(.78)}}
@keyframes shimmer{from{transform:translateX(-100%)}to{transform:translateX(220%)}}
@keyframes ready{0%,100%{box-shadow:0 12px 30px -12px rgba(var(--acc-rgb),.8),0 0 0 0 rgba(var(--acc-rgb),.34)}
  50%{box-shadow:0 12px 30px -12px rgba(var(--acc-rgb),.8),0 0 0 9px rgba(var(--acc-rgb),0)}}
@keyframes drift{0%,100%{transform:translate(0,0)}50%{transform:translate(18px,-14px)}}

#app{height:100%;display:flex;flex-direction:column;position:relative;overflow:hidden;
  background:
    radial-gradient(900px 460px at 10% -12%,rgba(var(--acc-rgb),.13),transparent 62%),
    radial-gradient(780px 460px at 98% 2%,rgba(var(--info-rgb),.10),transparent 60%),
    radial-gradient(1100px 560px at 50% 116%,rgba(var(--acc-rgb),.07),transparent 62%),
    var(--bg)}
.navtabs{display:flex;gap:3px;padding:3px;border:1px solid var(--line);border-radius:12px;background:rgba(255,255,255,.04);margin:0 10px}
.navtab{border:0;background:transparent;color:var(--ink3,#9fb3c8);font:inherit;font-size:13px;line-height:1;padding:8px 15px;border-radius:9px;cursor:pointer;white-space:nowrap;transition:background .15s,color .15s}
.navtab:hover{color:var(--ink,#e9f1fb);background:rgba(255,255,255,.06)}
.navtab.on{background:#2ee6a6;color:#04231a;font-weight:600}
#backupPage{position:absolute;inset:0;z-index:40;display:none;background:#0b1017}
#backupPage.on{display:block}
#backupPage iframe{width:100%;height:100%;border:0;display:block}
#app::before{content:"";position:absolute;inset:0;pointer-events:none;z-index:0;
  background-image:radial-gradient(rgba(255,255,255,.05) 1px,transparent 1px);
  background-size:24px 24px;
  -webkit-mask-image:radial-gradient(900px 620px at 50% 22%,#000 0%,transparent 78%);
  mask-image:radial-gradient(900px 620px at 50% 22%,#000 0%,transparent 78%)}
#app::after{content:"";position:absolute;width:520px;height:520px;right:-140px;top:-180px;border-radius:50%;
  background:radial-gradient(circle,rgba(var(--acc-rgb),.10),transparent 66%);pointer-events:none;z-index:0;
  animation:drift 22s ease-in-out infinite}

/* ---------- 标题栏 ---------- */
#titlebar{height:var(--tb);flex:none;display:flex;align-items:center;padding-left:16px;
  border-bottom:1px solid var(--line);position:relative;z-index:30;
  background:linear-gradient(180deg,rgba(255,255,255,.028),rgba(255,255,255,0));
  animation:fade .4s ease both}
.brand{display:flex;align-items:center;gap:10px}
.logo{width:30px;height:30px;border-radius:10px;display:grid;place-items:center;overflow:hidden;
  background:linear-gradient(140deg,var(--accHi),var(--acc));color:var(--accInk);
  box-shadow:0 6px 18px -8px rgba(var(--acc-rgb),.9),inset 0 1px 0 rgba(255,255,255,.4)}
.logo svg{width:17px;height:17px}
.logo img{width:100%;height:100%;display:block;object-fit:cover}
.bname{font-size:16px;font-weight:600;letter-spacing:.3px}
.tsep{width:1px;height:20px;background:var(--line2);margin:0 14px}
.status{display:inline-flex;align-items:center;gap:8px;height:30px;padding:0 13px;border-radius:999px;
  font-size:13.5px;color:var(--ink2);background:var(--raise);border:1px solid var(--line);
  white-space:nowrap;flex:none;transition:color .2s,border-color .2s,background .2s}
.status .dot{width:7px;height:7px;border-radius:50%;background:var(--ink4);transition:background .2s}
.status.live{color:var(--acc);border-color:var(--accLine);background:var(--accDim)}
.status.live .dot{background:var(--acc);animation:beat 1.4s ease-in-out infinite}
.ticon{width:38px;height:38px;border-radius:var(--r3);display:grid;place-items:center;color:var(--ink3);
  transition:background .15s,color .15s,transform .12s}
.ticon:hover{background:var(--hover);color:var(--ink)}
.ticon:active{transform:scale(.93)}
.ticon svg{width:19px;height:19px}
.wbtn{width:46px;height:36px;margin:0 3px;border-radius:12px;display:grid;place-items:center;color:var(--ink3);
  transition:background .16s,color .16s}
.wbtn:hover{background:var(--hover);color:var(--ink)}
.wbtn.close:hover{background:#E5484D;color:#fff}
.wbtn svg{width:12px;height:12px}

/* ---------- 连接状态条 ---------- */
#linkbar{display:flex;align-items:center;gap:12px;padding:7px 22px;border-bottom:1px solid var(--line);
  position:relative;z-index:12;background:rgba(255,255,255,.014);min-height:38px}
#linkbar .lbtitle{font-size:12px;color:var(--ink4);letter-spacing:.4px;flex:none}
#linkChips{display:flex;align-items:center;gap:8px;flex-wrap:wrap;min-width:0}
.lchip{display:inline-flex;align-items:center;gap:7px;height:25px;padding:0 10px;border-radius:999px;
  font-size:12px;color:var(--ink3);background:var(--raise);border:1px solid var(--line);white-space:nowrap}
.lchip i{width:6px;height:6px;border-radius:50%;background:var(--ink4);flex:none}
.lchip.ok{color:var(--ink2);border-color:var(--accLine);background:var(--accDim)}
.lchip.ok i{background:var(--acc);box-shadow:0 0 0 3px rgba(var(--acc-rgb),.16)}
.lchip.off{color:var(--ink4)}
.lchip.warn{color:#ffd28a;border-color:rgba(255,192,74,.45);background:rgba(255,192,74,.10)}
.lchip.warn i{background:#ffc04a;box-shadow:0 0 0 3px rgba(255,192,74,.16)}

/* ---------- 提示条 ---------- */
#banner{display:none;align-items:center;gap:12px;padding:11px 22px;font-size:13.5px;color:#FDE68A;
  background:rgba(251,191,36,.10);border-bottom:1px solid rgba(251,191,36,.24);position:relative;z-index:20}
#banner.on{display:flex;animation:fade .3s ease both}
#banner b{color:var(--warn);font-weight:600}
#live{display:none;align-items:center;gap:13px;padding:10px 22px;border-bottom:1px solid var(--line);
  background:rgba(var(--acc-rgb),.07);position:relative;z-index:20}
#live.on{display:flex;animation:fade .3s ease both}
#live .lvdot{width:8px;height:8px;flex:none;border-radius:50%;background:var(--acc);
  animation:beat 1.4s ease-in-out infinite}
#liveText{font-size:13.5px;color:var(--ink2);white-space:nowrap}
.lvbar{flex:1;min-width:40px;height:5px;border-radius:5px;background:var(--raise);overflow:hidden}
.lvbar i{display:block;height:100%;width:0;border-radius:5px;
  background:linear-gradient(90deg,var(--acc),var(--accHi));transition:width .3s ease}

/* ---------- 入站确认条（自动接受关着时等用户点） ---------- */
#offer{display:none;align-items:center;gap:12px;padding:10px 22px;border-bottom:1px solid var(--line);
  background:rgba(251,191,36,.08);position:relative;z-index:20}
#offer.on{display:flex;animation:fade .3s ease both}
#offer .lvdot{width:8px;height:8px;flex:none;border-radius:50%;background:var(--warn);
  animation:beat 1.4s ease-in-out infinite}
#offerText{font-size:13.5px;color:var(--ink2)}

/* ---------- 主区：两栏 ---------- */
#stage{flex:1;min-height:0;position:relative;z-index:1}
#main{position:absolute;inset:0;display:grid;grid-template-columns:372px minmax(0,1fr)}
.pane{display:flex;flex-direction:column;min-height:0;min-width:0;animation:rise .5s var(--ease) both}
#paneSend{animation-delay:.07s}
#paneDevices{border-right:1px solid var(--line);
  background:linear-gradient(180deg,rgba(255,255,255,.03),rgba(255,255,255,0) 46%)}
.phead{display:flex;align-items:center;gap:11px;padding:24px 26px 16px;flex:none}
.phead h2{font-size:19px;font-weight:600;letter-spacing:.2px}
.phead .sub{font-size:13.5px;color:var(--ink3);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}

.peerlist{flex:1;min-height:0;overflow:auto;padding:0 16px 16px}
.peer{display:flex;align-items:center;gap:13px;padding:14px 15px;border-radius:var(--r2);
  border:1px solid transparent;cursor:pointer;
  transition:background .16s,border-color .16s,transform .16s,box-shadow .16s}
.peer:hover{background:var(--hover);border-color:var(--line2);transform:translateY(-1px)}
.peer.sel{background:var(--accDim);border-color:var(--accLine);
  box-shadow:0 10px 26px -16px rgba(var(--acc-rgb),.9)}
.peer.in{animation:rise .38s var(--ease) both}
.peer .ico{width:42px;height:42px;flex:none;border-radius:14px;display:grid;place-items:center;
  background:var(--raise);color:var(--ink2);transition:background .16s,color .16s}
.peer:hover .ico{background:var(--hover)}
.peer.sel .ico{background:linear-gradient(140deg,rgba(var(--acc-rgb),.28),rgba(var(--acc-rgb),.12));color:var(--acc)}
.peer .ico svg{width:21px;height:21px}
.peer .txt{min-width:0;flex:1}
.peer .nm{font-size:15px;font-weight:500;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.peer .ad{font-size:12.5px;color:var(--ink3);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;margin-top:2px}
.peer .pick{width:20px;height:20px;flex:none;border-radius:50%;border:1.6px solid var(--line2);
  display:grid;place-items:center;transition:all .16s}
.peer.sel .pick{border-color:var(--acc);background:var(--acc)}
.peer.sel .pick::after{content:"";width:7px;height:7px;border-radius:50%;background:var(--accInk)}

.empty{padding:38px 16px;text-align:center;color:var(--ink3)}
.empty .et{font-size:15px;font-weight:600;color:var(--ink2)}
.empty .es{font-size:13px;color:var(--ink4);margin-top:7px;line-height:1.65}

.manual{flex:none;display:flex;gap:9px;padding:14px;border-top:1px solid var(--line)}
.manual input{flex:1;min-width:0;height:38px;padding:0 13px;border-radius:var(--r3);
  background:var(--bg);border:1px solid var(--line2);outline:none;font-size:13.5px;color:var(--ink);
  transition:border-color .16s,box-shadow .16s}
.manual input::placeholder{color:var(--ink4)}
.manual input:focus{border-color:var(--accLine);box-shadow:0 0 0 3px rgba(var(--acc-rgb),.12)}

/* ---------- 发送栏 ---------- */
.dropzone{flex:1;min-height:170px;margin:0 26px;border:1.6px dashed var(--line2);border-radius:24px;
  display:flex;flex-direction:column;align-items:center;justify-content:center;gap:10px;position:relative;
  overflow:hidden;transition:border-color .2s,background .2s}
.dropzone::before{content:"";position:absolute;width:280px;height:280px;border-radius:50%;
  background:radial-gradient(circle,rgba(var(--acc-rgb),.12),transparent 68%);pointer-events:none;
  transition:transform .4s var(--ease),opacity .3s;opacity:.7}
.dropzone:hover{border-color:var(--accLine);background:rgba(var(--acc-rgb),.04)}
.dropzone:hover::before{transform:scale(1.25);opacity:1}
.dropzone.drag{border-color:var(--acc);background:var(--accDim)}
.dropzone > *{position:relative}
.dz-ico{width:54px;height:54px;border-radius:18px;display:grid;place-items:center;
  background:linear-gradient(150deg,var(--hover),var(--raise));color:var(--acc);
  box-shadow:0 14px 30px -16px rgba(var(--acc-rgb),.7),inset 0 1px 0 rgba(255,255,255,.09)}
.dz-ico svg{width:25px;height:25px}
.dz-title{font-size:17px;font-weight:500;margin-top:4px}
.dz-sub{font-size:13.5px;color:var(--ink4)}
.dz-btns{display:flex;gap:10px;margin-top:8px}
.dropzone.compact{flex:none;min-height:0;flex-direction:row;justify-content:space-between;
  padding:14px 18px;margin-bottom:14px;border-radius:18px}
.dropzone.compact::before{display:none}
.dropzone.compact .dz-ico,.dropzone.compact .dz-sub{display:none}
.dropzone.compact .dz-title{font-size:14px;color:var(--ink2);margin:0}
.dropzone.compact .dz-btns{margin:0}

.filelist{flex:0 1 auto;min-height:0;max-height:100%;overflow:auto;margin:0 26px;border:1px solid var(--line);
  border-radius:18px;background:var(--panel)}
.fitem{display:flex;align-items:center;gap:12px;padding:11px 14px;border-bottom:1px solid var(--line);
  transition:background .14s}
.fitem:last-child{border-bottom:0}
.fitem:hover{background:rgba(255,255,255,.025)}
.fitem.in{animation:rise .32s var(--ease) both}
.fitem .fico{width:30px;height:30px;flex:none;border-radius:10px;display:grid;place-items:center;
  background:var(--raise);color:var(--ink3)}
.fitem .fico svg{width:16px;height:16px}
.fmeta{min-width:0;flex:1}
.fmeta .fn{font-size:14px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.fmeta .fp{font-size:12.5px;color:var(--ink4);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.fx{width:28px;height:28px;flex:none;border-radius:10px;display:grid;place-items:center;color:var(--ink4);
  transition:background .14s,color .14s,transform .12s}
.fx:hover{background:rgba(251,113,133,.15);color:var(--bad)}
.fx.locate:hover{background:var(--accDim);color:var(--acc)}
.fx:active{transform:scale(.9)}
.fx svg{width:12px;height:12px}

.addpath{flex:none;padding:12px 26px 0;margin-top:auto}
.addpath input{width:100%;height:38px;padding:0 13px;border-radius:var(--r3);background:var(--bg);
  border:1px solid var(--line2);outline:none;font-size:13.5px;transition:border-color .16s,box-shadow .16s}
.addpath input::placeholder{color:var(--ink4)}
.addpath input:focus{border-color:var(--accLine);box-shadow:0 0 0 3px rgba(var(--acc-rgb),.12)}

.opts{flex:none;display:flex;gap:9px;flex-wrap:wrap;padding:16px 26px 0}
.pill{height:34px;padding:0 14px;border-radius:999px;border:1px solid var(--line2);color:var(--ink2);
  font-size:13.5px;display:inline-flex;align-items:center;gap:8px;
  transition:background .16s,border-color .16s,color .16s,transform .12s}
.pill:hover{background:var(--hover)}
.pill:active{transform:scale(.97)}
.pill i{width:7px;height:7px;border-radius:50%;background:var(--ink4);transition:background .16s,box-shadow .16s}
.pill.on{background:var(--accDim);border-color:var(--accLine);color:var(--acc)}
.pill.on i{background:var(--acc);box-shadow:0 0 0 3px rgba(var(--acc-rgb),.2)}

/* 自绘下拉：原生 <select> 的弹出菜单由系统绘制，CSS 管不到，棱角和配色都跟界面打架 */
.dd{position:relative;cursor:pointer}
.dd b{font-weight:500}
.dd .chev{width:13px;height:13px;flex:none;opacity:.7;transition:transform .24s var(--ease)}
.dd.open{border-color:var(--accLine);background:var(--accDim);color:var(--acc)}
.dd.open .chev{transform:rotate(180deg);opacity:1}
.ddmenu{position:absolute;bottom:calc(100% + 10px);left:0;min-width:138px;padding:7px;
  border-radius:17px;background:var(--panel);border:1px solid var(--line2);
  box-shadow:0 26px 64px rgba(0,0,0,.62),inset 0 1px 0 rgba(255,255,255,.09);
  display:none;flex-direction:column;gap:2px;z-index:40}
.dd.open .ddmenu{display:flex;animation:pop .22s var(--ease) both}
.ddmenu button{height:38px;padding:0 13px;border-radius:11px;font-size:14px;color:var(--ink2);
  display:flex;align-items:center;justify-content:space-between;gap:12px;
  transition:background .14s,color .14s}
.ddmenu button:hover{background:var(--hover);color:var(--ink)}
.ddmenu button.on{background:var(--accDim);color:var(--acc)}
.ddmenu button.on::after{content:"";width:6px;height:6px;border-radius:50%;background:var(--acc)}

.sendbar{flex:none;display:flex;align-items:center;gap:16px;padding:22px 26px 26px}
.sendinfo{font-size:13.5px;color:var(--ink3);min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}

/* ---------- 按钮 ---------- */
.btn{height:40px;padding:0 17px;border-radius:var(--r3);border:1px solid var(--line2);background:var(--raise);
  color:var(--ink);display:inline-flex;align-items:center;gap:9px;font-size:14px;white-space:nowrap;
  transition:background .16s,border-color .16s,opacity .16s,transform .1s,box-shadow .16s,filter .16s}
.btn:hover{background:var(--hover);border-color:rgba(255,255,255,.2)}
.btn:active{transform:translateY(1px) scale(.99)}
.btn svg{width:16px;height:16px}
.btn.sm{height:32px;padding:0 12px;font-size:13.5px;gap:7px}
.btn.sm svg{width:14px;height:14px}
.btn.ghost{background:transparent;border-color:transparent;color:var(--ink2)}
.btn.ghost:hover{background:var(--hover);color:var(--ink)}
.btn.primary{background:linear-gradient(180deg,var(--accHi),var(--acc));border-color:transparent;
  color:var(--accInk);font-weight:600;box-shadow:0 12px 30px -12px rgba(var(--acc-rgb),.8),inset 0 1px 0 rgba(255,255,255,.4)}
.btn.primary:hover{filter:brightness(1.06)}
.btn.primary:not(:disabled){animation:ready 2.4s ease-in-out infinite}
.btn.primary:disabled{opacity:.3;cursor:not-allowed;animation:none;box-shadow:none;filter:saturate(.4)}
.btn.danger{color:var(--bad);border-color:rgba(251,113,133,.34);background:rgba(251,113,133,.09)}
.btn.danger:hover{background:rgba(251,113,133,.18)}
.btn.lg{height:48px;padding:0 30px;font-size:15.5px;border-radius:var(--r2)}
.ibtn{width:32px;height:32px;border-radius:var(--r3);display:grid;place-items:center;color:var(--ink3);
  transition:background .16s,color .16s,transform .12s}
.ibtn:hover{background:var(--hover);color:var(--ink)}
.ibtn:active{transform:rotate(-90deg)}
.ibtn svg{width:17px;height:17px}

/* ---------- 传输视图 ---------- */
#xfer{position:absolute;inset:0;display:none;align-items:center;justify-content:center;padding:30px}
#app.xfer #main{display:none}
#app.xfer #xfer{display:flex}
.xwrap{width:100%;max-width:880px;background:linear-gradient(180deg,var(--raise),var(--panel));
  border:1px solid var(--line2);border-radius:28px;padding:30px 32px 28px;display:flex;flex-direction:column;gap:20px;
  box-shadow:0 40px 90px rgba(0,0,0,.55),inset 0 1px 0 rgba(255,255,255,.07)}
#app.xfer .xwrap{animation:pop .45s var(--ease) both}
.xhead{display:flex;align-items:center;gap:12px}
.xtag{display:inline-flex;align-items:center;gap:8px;height:30px;padding:0 13px;border-radius:999px;
  font-size:13.5px;font-weight:500}
.xtag i{width:7px;height:7px;border-radius:50%;background:currentColor;animation:beat 1.4s ease-in-out infinite}
.xtag.send{color:var(--acc);background:var(--accDim)}
.xtag.recv{color:var(--info);background:var(--infoDim)}
.xpeer{font-size:15px;color:var(--ink2);min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.xmain{display:flex;flex-direction:column;gap:12px}
.xspeed{display:flex;align-items:baseline;gap:11px}
.xspeed b{font-size:78px;line-height:1;font-weight:650;letter-spacing:-2px;
  font-variant-numeric:tabular-nums;background:linear-gradient(180deg,#fff,var(--accHi));
  -webkit-background-clip:text;background-clip:text;color:transparent}
.xspeed small{font-size:17px;color:var(--ink3);font-weight:500}
.xbar{height:8px;border-radius:8px;background:var(--raise);overflow:hidden;position:relative}
.xbar i{display:block;height:100%;width:0;border-radius:8px;
  background:linear-gradient(90deg,var(--acc),var(--accHi));transition:width .3s ease;position:relative;overflow:hidden}
.xbar i::after{content:"";position:absolute;inset:0;width:40%;
  background:linear-gradient(90deg,transparent,rgba(255,255,255,.45),transparent);
  animation:shimmer 1.6s linear infinite}
.xline{display:flex;justify-content:space-between;font-size:13.5px;color:var(--ink3);
  font-variant-numeric:tabular-nums}
.xstats{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px}
.stat{padding:14px 16px;border-radius:var(--r2);background:linear-gradient(180deg,var(--raise),var(--panel));
  border:1px solid var(--line);transition:border-color .16s,transform .16s}
.stat:hover{border-color:var(--line2);transform:translateY(-1px)}
.stat span{display:block;font-size:12.5px;color:var(--ink4)}
.stat b{display:block;font-size:18px;font-weight:600;margin-top:4px;font-variant-numeric:tabular-nums;
  white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
#xChart{width:100%;height:168px;display:block}
.xacts{display:flex;align-items:center;gap:16px}
.xacts .note{font-size:13px;color:var(--ink4)}

/* ---------- 侧栏 ---------- */
#mask{position:absolute;inset:var(--tb) 0 0 0;background:rgba(4,6,9,.6);opacity:0;pointer-events:none;
  transition:opacity .26s;z-index:15;backdrop-filter:blur(3px)}
#mask.on{opacity:1;pointer-events:auto}
.sheet{position:absolute;top:var(--tb);right:0;bottom:0;width:480px;max-width:100%;
  background:linear-gradient(180deg,var(--panel),var(--bg));
  border-left:1px solid var(--line2);border-radius:22px 0 0 0;display:flex;flex-direction:column;z-index:20;
  transform:translateX(102%);transition:transform .3s var(--ease)}
.sheet.on{transform:none;box-shadow:-32px 0 80px rgba(0,0,0,.55)}
.shead{flex:none;display:flex;align-items:center;gap:12px;padding:22px 24px 17px;border-bottom:1px solid var(--line)}
.shead h3{font-size:19px;font-weight:600}
.sbody{flex:1;min-height:0;overflow:auto;padding:6px 24px 26px}
.sheet.on .blk{animation:rise .4s var(--ease) both}
.sheet.on .blk:nth-child(2){animation-delay:.06s}
.sheet.on .blk:nth-child(3){animation-delay:.12s}
/* 电脑备份（备份仓库 + 应用选择/恢复）：宽抽屉 + 内嵌 /backup 页面 */
#sheet-backup{width:min(840px,96vw)}
#sheet-backup .shead{padding:14px 20px 12px}
#sheet-backup .sbody{padding:0;overflow:hidden}
#backupFrame{display:block;width:100%;height:100%;border:0;background:#0b1017}
.blk{padding:18px 0}
.blk + .blk{border-top:1px solid var(--line)}
.bh{font-size:12.5px;color:var(--ink4);letter-spacing:.5px;margin-bottom:12px}
.bb{display:flex;flex-direction:column;gap:13px}
.fld{display:flex;flex-direction:column;gap:7px}
.fld label{font-size:13.5px;color:var(--ink2)}
.fld input{height:40px;padding:0 13px;border-radius:var(--r3);background:var(--bg);
  border:1px solid var(--line2);outline:none;font-size:14px;width:100%;
  transition:border-color .16s,box-shadow .16s}
.fld input:focus{border-color:var(--accLine);box-shadow:0 0 0 3px rgba(var(--acc-rgb),.12)}
.fld input[readonly]{color:var(--ink3)}
.inline{display:flex;gap:9px}
.inline input{flex:1;min-width:0}
.kv{display:flex;align-items:baseline;gap:14px;padding:7px 0;font-size:14px}
.kv .k{width:92px;flex:none;color:var(--ink3);font-size:13.5px}
.kv .v{min-width:0;flex:1;color:var(--ink2);word-break:break-all}
.rowbtn{display:flex;gap:9px;flex-wrap:wrap}
.note{font-size:13px;color:var(--ink4);line-height:1.65}

/* ---------- 主题色卡 ---------- */
.themes{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));gap:9px}
.thsw{padding:7px 7px 8px;border-radius:14px;border:1px solid var(--line);background:var(--raise);
  display:flex;flex-direction:column;gap:7px;text-align:left;
  transition:border-color .16s,background .16s,transform .12s}
.thsw:hover{border-color:var(--line2);transform:translateY(-1px)}
.thsw i{display:block;height:40px;border-radius:10px;position:relative;overflow:hidden;
  box-shadow:inset 0 1px 0 rgba(255,255,255,.16)}
.thsw i::after{content:"";position:absolute;left:8px;top:8px;width:15px;height:15px;border-radius:50%;
  background:var(--dot);box-shadow:0 2px 6px rgba(0,0,0,.28)}
.thsw b{font-size:12px;font-weight:500;color:var(--ink2);white-space:nowrap}
.thsw.on{border-color:var(--accLine);background:var(--accDim)}
.thsw.on b{color:var(--ink)}
.thsw.on i{outline:1.5px solid var(--acc);outline-offset:1.5px}

.seg{display:inline-flex;padding:3px;border-radius:var(--r3);background:var(--raise);border:1px solid var(--line)}
.seg button{height:30px;padding:0 14px;border-radius:9px;font-size:13.5px;color:var(--ink3);
  transition:background .16s,color .16s}
.seg button.on{background:var(--hover);color:var(--ink)}
.search{flex:1;min-width:0;height:36px;padding:0 13px;border-radius:var(--r3);background:var(--bg);
  border:1px solid var(--line2);outline:none;font-size:13.5px;transition:border-color .16s,box-shadow .16s}
.search:focus{border-color:var(--accLine);box-shadow:0 0 0 3px rgba(var(--acc-rgb),.12)}
.search::placeholder{color:var(--ink4)}
.histbar{display:flex;gap:9px;align-items:center;padding:16px 0 12px}
.hrow{display:flex;align-items:center;gap:13px;padding:12px 4px;border-bottom:1px solid var(--line);
  transition:background .14s}
.hrow:hover{background:rgba(255,255,255,.025)}
.hrow:last-child{border-bottom:0}
.hrow .ar{width:34px;height:34px;flex:none;border-radius:12px;display:grid;place-items:center;font-size:15px}
.hrow .ar.up{color:var(--acc);background:var(--accDim)}
.hrow .ar.down{color:var(--info);background:var(--infoDim)}
.hrow .tx{min-width:0;flex:1}
.hrow .t1{font-size:14px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.hrow .t2{font-size:12.5px;color:var(--ink4);margin-top:2px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.hrow .tm{font-size:12.5px;color:var(--ink4);flex:none}

.switch{display:flex;align-items:center;gap:14px;padding:12px 14px;border-radius:var(--r3);
  border:1px solid var(--line2);cursor:pointer;transition:background .16s,border-color .16s}
.switch:hover{background:var(--hover)}
.switch .t{flex:1;min-width:0}
.switch .t b{display:block;font-size:14px;font-weight:500}
.switch .t span{display:block;font-size:12.5px;color:var(--ink4);margin-top:2px}
.switch .box{width:40px;height:23px;flex:none;border-radius:23px;background:var(--raise);
  border:1px solid var(--line2);position:relative;transition:background .2s,border-color .2s}
.switch .box i{position:absolute;top:2.5px;left:2.5px;width:16px;height:16px;border-radius:50%;
  background:var(--ink3);transition:transform .22s var(--ease),background .2s}
.switch.on{border-color:var(--accLine);background:var(--accDim)}
.switch.on .box{background:var(--acc);border-color:var(--acc)}
.switch.on .box i{transform:translateX(17px);background:var(--accInk)}

/* ---------- toast ---------- */
#toast{position:fixed;left:50%;bottom:30px;transform:translate(-50%,16px);max-width:min(620px,86vw);
  padding:12px 20px;border-radius:var(--r2);background:var(--hover);border:1px solid var(--line2);
  font-size:14px;color:var(--ink);opacity:0;pointer-events:none;transition:opacity .2s,transform .26s var(--ease);
  z-index:60;box-shadow:0 18px 46px rgba(0,0,0,.55)}
#toast.on{opacity:1;transform:translate(-50%,0)}
#toast.good{border-color:var(--accLine);color:#A7F3E6}
#toast.bad{border-color:rgba(251,113,133,.42);color:#FECDD3}

@media (max-width:920px){
  #main{grid-template-columns:minmax(0,1fr);grid-template-rows:minmax(190px,36%) minmax(0,1fr)}
  #paneDevices{border-right:0;border-bottom:1px solid var(--line)}
  #linkbar{flex-wrap:wrap;align-items:flex-start}
  .lchip{white-space:normal;height:auto;min-height:25px;line-height:1.4;padding:4px 10px}
  #paneSend{overflow-y:auto}
  #paneSend .dropzone{flex:none;min-height:150px}
  .xstats{grid-template-columns:repeat(3,minmax(0,1fr))}
  .xspeed b{font-size:60px}
}
@media (max-width:620px){
  .tsep{display:none}
  .status{display:none}
  .xspeed b{font-size:52px}
}
@media (prefers-reduced-motion:reduce){
  *{animation-duration:.01ms!important;animation-iteration-count:1!important;transition-duration:.01ms!important}
}
</style>
</head>
<body>
<div id="app">

  <!-- ===== 标题栏 ===== -->
  <header id="titlebar">
    <div class="brand">
      <div class="logo"><img src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAEgAAABICAYAAABV7bNHAAAXTklEQVR4nMVce4wdV33+zpmZe3fXu9ldP9ZxNvYmdojjYJKAQwRJLBcwcYmoKmgdpRRQhVqJtIkAkT8QhYYUUEEqLTR/UNKUSiQqEUmohNqgPAgEAkSIpTXBxI/EsRM7jh/xY5/33pk5p/r9zmPOzN67e3dt2rHv3nPnzpzHd77f85y5AvMd27bFePrpjIrDW7YPirreDq13aK2uhcCYBoYASC0ENAAB8Dvos9AQdEZIU5b0LX0WEPSS0txD54XkdzoP6coSiMw7X8PngzLVYb93nyXXVbRhO6QgxBkNHBJS/FILPBY30icP3Hvv2eoY2x1igfN6+Ibt6yKN2wB9KwQuYTCUgtaa26ZL6ZxBBtDuTgbEgUVvRecJECn5Iv4fAuPBCsHwgNDF0gDD5+h+VxZlkLl5C5KdEDqv8xxKqYMAHkyb6deP3nvvy9C210LYURQHd7N03HUXnaML9aob3nFnDL1LxvJTDI5SWmcpt2ARMpf6aok1jkp63lngPlF/DOWKa0sXMwdLXxhi2LMWXMLJgekZGL4LobVSSmdZrnOlpZSXRLXap+Jasuvi2267k4Ghlxl7W6aYY+fOCA89lK9++9tHtOz7loiiHXmW0iAyDUTEDzduQseNzcDiBcwwys8gddxNBxXMTJtRmYEVTLAixUyxg4scO0jkwsHbchTZe0L2EYSGncWEmD80r/RHKZVDiFgkNahG87HW5OSHjz3wwHGHQRsG3SXpi+EtN6zTovdpIeUOlaaprTGmkRlwPEIFe7isAjaETA0ZVuKQAZe/tsxjVpmBeCY55VadUxF0n98sME70vP4yLxmKrRBCShkLAqrZSGUt2ZEM9D+95kMfWsfgBEzyGoO6smbLthVZIp4RUbRRqzwFkJgBFH0lvEglu7+sY9xI6c2NzDFIlvUAX2YZ4hWqLA/OKV/DmoJVnjlh2X325yzbnHIPKKSVYZDXofRO55RKRZIkeau1V2ncePQb33gdn/ucwN13K8P5nTu5ppbU34aMN6o0zbTSCVdiEbLU5LaUpWuJSQWCc4hS4jkr9ArDHHvCmfAz6MS1w2HBL8pO9AIRdaIbTFY4h4BIVLOZyaS2EXn+bf7+t7+1tW3bxjI3vOXGT4g43q7SVgqImHWMcuNSofwakNyseBHqJHrFPeaju86cZwCC+61mK5Cia9qKaDhQEkmqiYCwsJasodF35rxR8c6qUt2mKGLVmE2j3p7tF37kI59gUdu2jTQbxPKr33aRjuM9Uog+nkrnRAgCxRQZnMCMm4E436ZMBGtq5oiYUczOFAf+iheNwqwXOsMOMBStirhJL2aRf5fuswBU7sQph/ZlK15aQedG5MjQGT7oGZmmVxz+1rdeZd2jInmHjKJ+rXLFE8ZsoQosFHyfBaUidlyjqTcgQqG43LWeNZ4ZIRXmsi+8tHxP+GVVpMvsJF3g+matQRuGlm4VOldK1Gr9WSTu4PlesfH6gbxPPy+kvMiMhqY5tBzCmnLDmDndCbxoR3tW4awgJbRzBD2bnJm34iGjwsQzUypmnNk0P4PMu2VNcI7roj77CbeK2jKIQFOWPQGrFNFXpemraRRtirN6/m4polGd5+SSSx4uK1JnpQjlUMyCMoER6pdQ8fFt9l6eCqJmYcZZ+3A9yvgsdiBeJ/GMi4obEDDIX+NYQ4OzzicN3sp7Qd7AajkpsJJR1MdlqdNMiSgeTdLWu2MtcLOm3tuRmrDBAgPTWSNaTq9Y5U1fUUesw+csFMuoZZKhVlGP95z5O6rE3Rv4O9TpyIFjnQm2cCz7gAXBGA5pRcnWRabD+Uf0feBMOUfRiZ5XFZZJfH0hrtywAm6OtdJbtGnVwl0ZEJwJLYCxE2YHpwwb6CQD5mIzx0QTL1onqaiHRTCo3w2YtaqGjhybHGMCK0p2JByssamFlZQa2sVlltLuXsceL24esMCVoRnJcwpQthBAY2YAWnpd4cUMhVILwvU5ejPQRQYYitRpxi3DLNjMCGKGEzd3PQNSDJoA9gBY9hSdVxCMR2SZHTApzzgc4fbotLWSPoD24BSuC7ftmWRFUWuJnAc3FgN6yOiTikVwDEAb1tgT3AiBoRXSmRnE9ToQR8gmZhH11BDVaxw9s+ccoks9lsQ8afWSFR22qe2AKQNmzimAIiYpofIWlGohTnpBA1MqQ1zrg4hiGxcWk2EsL7XnwSiYVBE/rfSQjbEYbuv6eM8JfN6LmwXGi4z5rLMUoqeODX/2Pqx862bIJMHE/oM4+PDjmD16ElFPnf0MEctA8bu4y3XGZhosuz2T6Dx1mCijpTXZVt/onC1V3ppFvX8lRje9F/3LL2MmnDnxHF578XHkrQZkVLPibCbIxqqF+xK6BIE4O1ETyzZt0aGsFp594OLbGSicQ/uJRCaJcfXn78DI1muRzzT4G2LPzOFj+NWn/wFTh15jJhmqBz4oe7eFyfdmOcjdFHFV2fQ7B1OpFH2DF2LzOz+LvsHVLGF0yAQ4/drz2PvTr0CrzLsShcFBWyaFOsrGUzwVBdWcr8DXWv/AB3c2WrfoUyez6Rmsff92rNq6BY3jryObbfCrceI0ei8awRv+/BYrl9Re0HjoXHo/znS2oiytv+LEw/SPWML9zFOMXfNB9A6uRnN2GnneRJY3uDy8ZhPWvOE9SJtT5trMprG8H0Q6y9ZJfbReNQNDZZhr5BzfgjtN+qHqZxj0+Z/teFSvY8V1bzLMIT3DoYKArMVIJ6cwfNXlGNiwDnmz6c1oGM/ZgC5oR1XAcUrcAVOU87SB3qFRDK25CmmrBRElllmUEYiRpRqDq6+CFAlUlllAbVjhnEIOM5x4FSC5yaJ3yUhZupnBWyDIy4Q7Z0p+uh14ZHni2HnpVvSsEckV4oE+rN72VqgWcb+I4o3su44UAW+hE8JrHKMKj5c94KyBVWM3IOnpg9Y+vxV4+iSWrGJNDEb3hTEYvedUV4WVPCn2HAFUjp2cfSxmVvuWAybRzVIim2licv8hA5IXTds9KZA1mlj9juvQs2oYKssLZvjqbFsWjFCUqo4cl3n2CZwUSe8gRi57J/LMKO1g6kyePgamTh9A1pg2xiE3IHlgGDALeABaAY4VsWJQHRwcXQzcgWCVCoNw/CfjyNO0SNJ7z10gb6bou3g11tx0PdTsrHUCiwE7XefxL9HbUd523EbhdGHWmsbIZe9A39Aa5Hmrkg8yWRzq6+uHfl7SOaYeK1pVNoXM9UyyStr7W96JalPWZSYZHVTDmV17MLHnAFsuVoIhyUmRzzSx9n3b0Ts6AkWpplC3eeVcmHXPoCpItqyyFpv1tVe9Hzn5WNYqunwb6404wdSpgzhz+NeQsm5EzOobD1LgIPp3xyAeeFVJ+7dOrrIuYjpXKQEwNYOj33+GzX2RGLP/yBS3WugZWYn1H/xDKGKai7dsPWxpA5D8e4lJViwA5OkMxq79AHqHRpBnLW6jnGFQHNUf2/cDpLMTJhB2OSBNYhaKVSFyoR4qLKkiEXOepLOxATDaDjeYRS67zuSKHcHjTz2LqYNHIMlzDr1xujKSbNHW3LwVa959PbLJGbMCYQfswgcHkvFNCj3k9ATFZa3Zs1h1+e9h9E3vRavRNP5NqTUNEdUwM3ECx/f9EELW2avmuggknywrJ82cOxGmPZwakFXlGwKmbbkdqxxXqJONk6fxysNPQFqvOcweON2gmi1cfvsHMLhpPbLpWQNSIPtsmaog2c4KLZG1pjCwegM2vuvjLMphmtpFL9TnqBbh1d98D42zxyBFZJS6Z00FmCA/VPhcRdv0bpJj1RgsFLeOomfSECrPmEVH/+tpnN29H1Ffb+DcufBJsC8SL+vF5s9+lJ3IbKZhvGIPknlx5iLQD8QcUsr1C0aw+Q/uRtIzaPwaK1omxevAqWPyxCG8+tx/Ior6TDLMgmBAyueCpKtMCr1qFTKoC5B0KG7OPzJhQDY1jQP3PewDkhKDOEKRyGab6LloBFd/8WPoGx2xTJIVkJQZDIkguQrNafQMjeDqP/oS+pavQ9ayTqmzWEET1MZLP/8m0qkJ6/84i2VMfMikECgvYnMAo8xJu/Wikkxq7467IK/wuq1okC7q7cGJn4zjlf94EslQP3SWBeraHAbIWfStXYNrvvxJDGy8BOnEVAGStSKgRU8pkc5MoP/CDXjzrV9F/8gGZC0CtNA7bhJokTTp7cHR5x7FiT1PI0r6+FwhLgUAZtXctuX1UTE5YQBrrFggMp49JVbpksJub+GoLRN6HPjGd3Bm1z5EA8ugcufhBkBFkplTX7Uc13zpkxjZugXp2SkjbrZTFC60Zk5j5cYb8ZY//Rp6hy9G1pxlfVdlJ7Ejrvdi8rUX8cKPvg4pSA8acLwPFYQpZkLDkKKdwnagKYj6JVcG67yV3QOiskoalitJfcMQMuspll1yEd58z2eQDCxD3qQ4qbIOYOlPqREyyS/+y0N45ZHHmYXUJpvy62/Fxh0fZxFm98BsBykdrCNiirtm8D///jFMH3+J2eNWfEsJ8vKuCJsFLScDSwbY5S4YoMpAlwyS1hBxxMHr8re+EW/68p2QUcQDdCCFQDFbpEDc34dXv/cjHPi3hzn3c9m7bsfY225B2miZpL5daAkrIJ/GmHmN5x75NF7f/yzi+oDJVXGf7SaVYp9QZVylwK0CXgGcqI1d6ZfTlwRSFTAH0vQMVm69Fpu/8DGTfCOQHAtKNtqsnNaGl+G1H+9C9MI6jF61Fel0w6xlBP3gVRLHnCjmr37z3b/B8d0/RNxzgXEJglVUc2+FPS5H7UEwiTuzPORbKr6qjW3iFN/vBqRZrNz6Frzx7tshazXkDSNuIT4UKjSJDc0Iq09fCTm1DKcmGtBCoh5zAiS42ugcmVD4kGL3dz+H47ufYtPPJtwl10Lv2oFUYrzrsPfm/N8yRATQuk1+11PXIHUjegFIw1uuxJV/ewdqyweRT83yeToIqobKcWlPL3b0jeJCSo/GGU5Mxnhqb4IDJyXqSZA+YoXch9bsGex+6DM4RWJVAYeOnHwzYliwy80fnEp25QK70hGcMwAFg2sLEpaonwKd1H/ZWmy666+MaT87yQNoaoUN9T78xap1SCLwZ0riJ5FGrgTuf7YH+09EqMcaeZYjWdaHqWMv4Tff+QwmjuxF0jNg179Cv0hi/frLcPjIy2g2KRwJ9Fc4nqBYVs5Bjt9mv4tPQQp0vvRH1143zVaWI+rrwfRLR/Drj/8dTv74l0iGLmA2EI/eMzSCSApMZeTICV5tmW6Zidp+ZQuxVKBF31p/H07u/RnG7/soJo/sQ1zrZzfCWGZjollFaYWJs2eQkx/WNvit+nthRtO82KG094ra2iuCjYUBk4IyFmTSAtcRkyLaQEkWCdjwl3+C1bf8PpanCrePjNm1+3aHxr8+04sTrV4c+8VD2PO9r3DAKeM6CVJptwgp3Swj0Yo4pmMRK1mw+cdQJpFbtvCx2Fw26HliMD5K6Vf7px37+Drj91DooKXEC1+7H/v/6X7U7CBKKV/7j4MYIZDUY+x99Gt4/pEvAIo2MsTQOUXo9j5FDMsRyxgb1r8B/f0DiCgv7fraNti2rQRMcqurNp/jMww2FmvjOTvfVxeV+iMEs+vg1go7edy9PTj84KN48Z8fBOLY5r6D/nG8SmnTGvY//lUc/MF9iOJlRTLL6je24JS5TDMG5uLRMaxYvhK0tdJ0uRIu+bCD0re+oWDcLmFWrL5QVttS0LmTKO/ogCkbaxmYS5sw84B13KxQbHpwPgfpDspjT+49wGXeKVBRlJwpUDkmXt4NgcSkUUqeb7FRPUlinD51Ert378Lk5ARiCknczg23Pc0tVPI5ztqVNo2WjXwxrnjBwdFhd5oZPIJBLwYkVIDnYNamLDD3cOeFiqDTDIiTyre0k0Sh1ZiFlBFq9TpOHD9qzbvb3YE2bRODwknjL4teeL/JHOV8UDsxqVq4pVq1sOwYTVZojvap6CJlrZETZ5cSJVGVEa5583W49NINoK2VcVwzzVBqo03iz++ac/XYJGq5fp+I5/blYvWKXgxIHeuxtA71YqeX62+gD2mOs1YLmzdfg1MnT2BocDlGR9ei1WiUNmBx8w6QatkDU6Q6iiEURipeil7RncSt23oCMN0kVg83nhDYYiOXGYAU0q6aUubPLin53WVlKS8i5OCElya7Raba72Kr+uJFRrcz6d3W4xNu84uXX80t1p/MPUojjmI89+txjFw4ionJs3jllYNIanWT167ktgxZ7L2eRCGDK/0OXmbdeInKVxOhO1qrdvU4a1JM8UJKupibQE/wsyeS1+THf/FTVtIJr6i4p4/aj8G8dTAgoVXjw5RpMavLwYmio6ITSIEVcGUHTAe+LwTQXBa7fpiEfk9Pr2dVJU1Q3BuU24Lko4i5WMgFxUSHYhJQN1Cacyi6kMK29XqqW8+5XXneepw3XPKWdZsYLIy3XPc7q48QC9lJNxQD1V1V5mS6PbBtyvYCXuWxc0jObWatlLfA7e7t2ntvU3YgdVmPjebPQ+SOpbgBZpGRyjNa4Zhq4bhKMW3THhTZh+7AovqjzwdIbm2+i8oW06nuQLJiZv9NanIaDXNMOeRPZZtvN/2p9q1Df4o6A+kJGVSKbxYLku7cqXlBopkREhOnz6LZaPIqKQWFDhIuC6DZamHi1Bm2Um4L4LwgdS16RT/MFHVmHzOoa5D0AoB1CRL5JLV6Da8dOIT/fuYXGKgPoZYq9Cnwq54qDPQMYtezv8Lh/QdQr9X8gzUlkCoDxbxsmD8jUQIpKPto3j/GPU+ACXPh4r3uaj3cV0pqRfjm57+K0fVj2HjFZqRocnUJ6tj/wl7cd/c/QvIcuk4XDwLzjtkF2u7Y7w4ev3t6O3QDRLLqUkrziY7ZxEVlFjvnqOdmKGlNzDh7/cODeM+H/xibrruGr9wz/hy+f//DOHvyNGq9tIIRLt2U2xbd5MeXMAb7YJ4mgE4BYrjqZJ0zSHRUduqXHq+0DiVvBs9zpLSRoYeicQHdbHKCPkoS+8CMmLft3w1IVK86TXsUD1m6heFsR5lEtxYqLPsq2qdiIynRO3QB6vUav3qHBln8GBzvOXduW5+Twm47Bk6ea4hDlHId9x5/ZaC61EBF2VUVX0lpLsahNDES7YI1GU/ah0h7Chc3uFKd7QBbjCEqnsMal1LrR20vRTsG6E6VdeMGnC+Hsl0989V5rg4lU1uTrn5UtkTPE1D6SPD0ypzK9HyVnUOnzgmkeYDX51YPGy2d5Udmm9ETEq/vnYTWDxhL5nz/uXKsl6SLFtYHiwtNuhcZvdR6lFJC0iMEeAB7fzbJD3LFyO9Bnk/ZB3rn6CI+/h8cynMR4SU6lGxWdZ5NSdG8BxaQaPbU4SNa4y7z+zHaPFS0GJD0AoB1C9J5EeGyAdGLAVbrTESRhNJ3ze7adcT/sIB7IjZZMfY4hNxuHrKipx3mdwT/bxzKaj1dtrdYX0kjE3ES6zx9srF7/Cbs3Ek/9kILRHwY0eq/fEVcaz4jpNzIG3CESBZyBM+/QxnW2T2w3bTdESSNFHGUQOm9capunNo3/rr9ln/chA7jkU3tOxnr1k1a6T0QMoHWadk0zKV6wdglKnFfPocMZZdttxE3SkmmgsDJ1R5oddPUvvGTDhy6JNz8RyeixumjL2dNuQ1aPWZAYojN6l1HkOaJnsPyvErzHDKUiwHJlO2KJISIkkTn+WNR3NrW+O34y8BO2pXjo4owAnOHfUIfiFesu1NA/jWkHLKDoT8uuDW/+xDQu/xTNudhA5Y9cR62B7qfkDDLIUIK3m+t8jMAvth4/ld/Xx37fACF53XP8Pp1uVC3aYFbhRCXVNeuq50S51Fhh+VzAsk9Gl48nHxQaPmgiPB1w5pivJ2A6HTEnEenY3j9YE3o7UpgB6CvFQK084l/JrDawSWDtMBAl7iHktIBZyBwSAvxS0A81krlkzgw3tXPBP4vNYe6tL0K9HUAAAAASUVORK5CYII=" alt=""></div>
      <span class="bname">YYsend</span>
    </div>
    <div class="tsep"></div>
<div class="status" id="statusPill" title="接收与本机设置" style="cursor:pointer"><i class="dot"></i><span id="statusText">接收 · 空闲</span></div>
    <span class="sp"></span>
    <div class="navtabs" id="navTabs">
      <button class="navtab on" id="tabTransfer">传输文件</button>
      <button class="navtab" id="tabBackup">电脑备份</button>
    </div>
    <button class="ticon" id="btnGitHub" title="GitHub 开源仓库"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 3h7v7"/><path d="M21 3l-9 9"/><path d="M10 5H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5"/></svg></button>
    <button class="ticon" id="btnHist" title="传输记录"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 1 0 3-6.7"/><path d="M3 3v6h6"/><path d="M12 7v5l3 2"/></svg></button>
    <button class="ticon" id="btnSet" title="设置"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.6 1.6 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.6 1.6 0 0 0-1.8-.3 1.6 1.6 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.6 1.6 0 0 0-1-1.5 1.6 1.6 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.6 1.6 0 0 0 .3-1.8 1.6 1.6 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.6 1.6 0 0 0 1.5-1 1.6 1.6 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.6 1.6 0 0 0 1.8.3h.1a1.6 1.6 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.6 1.6 0 0 0 1 1.5 1.6 1.6 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.6 1.6 0 0 0-.3 1.8v.1a1.6 1.6 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.6 1.6 0 0 0-1.5 1z"/></svg></button>
    <div class="tsep"></div>
    <button class="wbtn" data-cmd="minimize" title="最小化"><svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.2" stroke-linecap="round"><path d="M1.5 6h9"/></svg></button>
    <button class="wbtn" data-cmd="maximize" title="最大化"><svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.2"><rect x="1.5" y="1.5" width="9" height="9" rx="1.2"/></svg></button>
    <button class="wbtn close" data-cmd="close" title="关闭"><svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"><path d="M2 2l8 8M10 2l-8 8"/></svg></button>
  </header>
  <div id="linkbar">
    <span class="lbtitle">连接状态</span>
    <div id="linkChips"></div>
  </div>

  <!-- ===== 低权限提示（只有拒绝了启动授权才会出现） ===== -->
  <div id="banner">
    <span><b>资源管理器打不开。</b>当前以低权限运行，Windows 不允许它驱动资源管理器窗口。重启 YYsend 并同意授权即可恢复。</span>
  </div>

  <!-- ===== 发送还在跑、但用户退回了流水线 ===== -->
  <div id="live">
    <i class="lvdot"></i>
    <span id="liveText">正在发送</span>
    <div class="lvbar"><i id="liveBar"></i></div>
    <button class="btn sm" id="btnLive">查看</button>
  </div>

  <!-- ===== 有人要发文件过来，但「自动接受」关着：等用户点接收/拒绝 ===== -->
  <div id="offer">
    <i class="lvdot"></i>
    <span id="offerText">收到文件</span>
    <span style="flex:1"></span>
    <button class="btn sm primary" id="btnOfferAccept">接收</button>
    <button class="btn sm ghost" id="btnOfferReject">拒绝</button>
  </div>

  <div id="stage">

    <!-- ========== 主区 ========== -->
    <main id="main">

      <!-- 左：设备 -->
      <section class="pane" id="paneDevices">
        <div class="phead">
          <h2>设备</h2>
          <span class="sub" id="peerSub">正在搜索…</span>
          <span class="sp"></span>
          <button class="ibtn" id="btnRefresh" title="重新搜索"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-3-6.7"/><path d="M21 3v6h-6"/></svg></button>
        </div>
        <div class="peerlist" id="peerList"></div>
        <div class="manual">
          <input type="text" id="manualAddr" class="mono" placeholder="手动填地址 192.168.1.20:42990" spellcheck="false">
          <button class="btn sm" id="btnUseAddr">用它</button>
        </div>
      </section>

      <!-- 右：发送 -->
      <section class="pane" id="paneSend">
        <div class="phead">
          <h2>发送</h2>
          <span class="sub" id="pickSub">还没选文件</span>
          <span class="sp"></span>
          <button class="btn sm ghost" id="btnClear">清空</button>
        </div>

        <div class="dropzone" id="dropzone">
          <div class="dz-ico"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 16V4"/><path d="m7 9 5-5 5 5"/><path d="M4 17v2a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-2"/></svg></div>
          <div class="dz-title">把文件拖到这里</div>
          <div class="dz-sub">或者从电脑里挑</div>
          <div class="dz-btns">
            <button class="btn" id="btnPickFiles"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><path d="M14 2v6h6"/></svg>选择文件</button>
            <button class="btn" id="btnPickDir"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>选择文件夹</button>
          </div>
        </div>

        <div class="filelist" id="fileList" style="display:none"></div>

        <div class="addpath">
          <input type="text" id="pathInput" class="mono" placeholder="也可以直接粘贴路径，回车添加" spellcheck="false">
        </div>

        <div class="opts">
          <button class="pill" id="optStrict" title="传完再算一遍 xxhash64，慢但可靠"><i></i>整文件校验</button>
          <span class="pill dd" id="optLanes">并行通道 <b id="lanesText">8 条</b>
            <svg class="chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m6 9 6 6 6-6"/></svg>
            <div class="ddmenu" id="lanesMenu">
              <button data-v="4">4 条</button>
              <button data-v="6">6 条</button>
              <button data-v="8">8 条</button>
              <button data-v="12">12 条</button>
              <button data-v="16">16 条</button>
            </div>
          </span>
        </div>

        <div class="sendbar">
          <div class="sendinfo" id="sendHint">先选设备和文件</div>
          <span class="sp"></span>
          <button class="btn primary lg" id="btnSend" disabled>
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M22 2 11 13"/><path d="M22 2 15 22l-4-9-9-4 20-7z"/></svg>
            发送
          </button>
        </div>
      </section>

    </main>

    <!-- ========== 传输视图 ========== -->
    <section id="xfer">
      <div class="xwrap">
        <div class="xhead">
          <span class="xtag send" id="xTag"><i></i><span id="xTagText">发送中</span></span>
          <span class="xpeer" id="xPeer">--</span>
          <span class="sp"></span>
          <button class="btn sm ghost" id="btnXBack">返回</button>
        </div>

        <div class="xmain">
          <div class="xspeed"><b id="xSpeed">0.0</b><small>MB/s</small></div>
          <div class="xbar"><i id="xBar"></i></div>
          <div class="xline"><span id="xPct">0%</span><span id="xEta">剩余 --</span></div>
        </div>

        <div class="xstats">
          <div class="stat"><span>已传</span><b id="xBytes">0 MB</b></div>
          <div class="stat"><span>文件</span><b id="xFiles">0 / 0</b></div>
          <div class="stat"><span>USB MB/s</span><b id="xUsbSpeed">0.0</b></div>
          <div class="stat"><span>2.4G MB/s</span><b id="x24Speed">0.0</b></div>
          <div class="stat"><span>5G MB/s</span><b id="x5Speed">0.0</b></div>
          <div class="stat"><span>峰值 MB/s</span><b id="xPeak">0.0</b></div>
          <div class="stat"><span>平均 MB/s</span><b id="xAvg">0.0</b></div>
          <div class="stat"><span>通道</span><b id="xCh">1</b></div>
        </div>

        <canvas id="xChart"></canvas>

        <div class="xacts">
          <button class="btn danger" id="btnCancelJob">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M15 9l-6 6"/><path d="M9 9l6 6"/></svg>
            取消传输
          </button>
          <span class="sp"></span>
          <span class="note">已传的部分会保留，下次发同一批文件自动续传</span>
        </div>
      </div>
    </section>

    <div id="mask"></div>

    <!-- ===== 侧栏：接收 ===== -->
    <aside class="sheet" id="sheet-recv">
      <div class="shead">
        <h3>接收</h3><span class="sp"></span>
        <button class="btn sm ghost" data-close>关闭</button>
      </div>
      <div class="sbody">
        <div class="blk">
          <div class="bh">接收目录</div>
          <div class="bb">
            <div class="mono" id="recvDir" style="font-size:13px;color:var(--ink2);word-break:break-all">--</div>
            <div class="rowbtn">
              <button class="btn sm" id="btnOpenDir">打开接收目录</button>
              <button class="btn sm" id="btnLocateLatest" style="display:none">打开最新文件位置</button>
              <button class="btn sm ghost" id="btnChangeDir">更改目录</button>
            </div>
          </div>
        </div>
        <div class="blk">
          <div class="bh">本机</div>
          <div>
            <div class="kv"><div class="k">设备名</div><div class="v" id="myName">--</div></div>
            <div class="kv"><div class="k">本机地址</div><div class="v mono" id="myIPs">--</div></div>
            <div class="kv"><div class="k">接收端口</div><div class="v mono" id="myPort">--</div></div>
            <div class="kv"><div class="k">USB 通道</div><div class="v" id="usbState">未连接</div></div>
          </div>
          <div class="rowbtn" style="margin-top:12px">
            <button class="btn sm ghost" id="btnUsbRebuild">重建 USB 通道</button>
          </div>
        </div>
        <div class="blk">
          <div class="bh">最近一次接收</div>
          <div id="recvLast"><span class="note">还没有接收记录</span></div>
        </div>
      </div>
    </aside>

    <!-- ===== 侧栏：历史 ===== -->
    <aside class="sheet" id="sheet-hist">
      <div class="shead">
        <h3>传输记录</h3><span class="sp"></span>
        <button class="btn sm ghost" data-close>关闭</button>
      </div>
      <div class="sbody">
        <div class="histbar">
          <div class="seg" id="histSeg">
            <button class="on" data-f="all">全部</button>
            <button data-f="send">发送</button>
            <button data-f="recv">接收</button>
          </div>
          <input type="text" class="search" id="histSearch" placeholder="搜文件名 / 设备" spellcheck="false">
          <button class="btn sm ghost" id="btnClearHist">清空</button>
        </div>
        <div class="note" id="histSub" style="padding-bottom:8px"></div>
        <div id="histList"></div>
      </div>
    </aside>

    <!-- ===== 侧栏：设置 ===== -->
    <aside class="sheet" id="sheet-set">
      <div class="shead">
        <h3>设置</h3><span class="sp"></span>
        <button class="btn sm ghost" data-close>关闭</button>
      </div>
      <div class="sbody">
        <div class="blk">
          <div class="bh">基本</div>
          <div class="bb">
            <div class="fld"><label>设备名（对方看到的就是这个）</label><input type="text" id="setName" spellcheck="false"></div>
            <div class="fld"><label>传输端口</label><input type="text" id="setPort" class="mono"></div>
            <div class="fld">
              <label>接收目录</label>
              <div class="inline">
                <input type="text" id="setDir" class="mono" readonly>
                <button class="btn sm" id="btnSetDir">选择…</button>
              </div>
            </div>
            <div class="switch" id="swAuto">
              <div class="t"><b>自动接受传入文件</b><span>关掉的话每次都要手动点同意</span></div>
              <div class="box"><i></i></div>
            </div>
            <div class="rowbtn" style="align-items:center">
              <button class="btn" id="btnSave">保存设置</button>
              <span class="note" id="saveHint"></span>
            </div>
          </div>
        </div>
        <div class="blk">
          <div class="bh">界面主题</div>
          <div class="themes" id="themePicker">
            <button class="thsw on" data-theme="ocean" title="深海青"><i style="background:linear-gradient(135deg,#0E131A,#2DD4BF);--dot:#5EEAD4"></i><b>深海青</b></button>
            <button class="thsw" data-theme="violet" title="暗夜紫"><i style="background:linear-gradient(135deg,#1C1434,#B794F6);--dot:#D8B4FE"></i><b>暗夜紫</b></button>
            <button class="thsw" data-theme="ember" title="暖阳橙"><i style="background:linear-gradient(135deg,#2A1610,#FB923C);--dot:#FDBA74"></i><b>暖阳橙</b></button>
            <button class="thsw" data-theme="forest" title="墨林绿"><i style="background:linear-gradient(135deg,#0D211B,#6EE7B7);--dot:#A7F3D0"></i><b>墨林绿</b></button>
            <button class="thsw" data-theme="graphite" title="石墨灰"><i style="background:linear-gradient(135deg,#171E2B,#A5B4FC);--dot:#C7D2FE"></i><b>石墨灰</b></button>
          </div>
          <div class="note" style="margin-top:10px">点击立即切换。Windows 和 Android 共用同一组主题，两端选同一个名字就是统一风格。</div>
        </div>
        <div class="blk">
          <div class="bh">关于</div>
          <div>
            <div class="kv"><div class="k">版本</div><div class="v" id="aboutVer">--</div></div>
            <div class="kv"><div class="k">网页版</div><div class="v mono" id="aboutWeb" style="font-size:13px">--</div></div>
            <div class="kv"><div class="k">开源仓库</div><div class="v"><a href="#" id="lnkGitHub" style="color:#5EEAD4;text-decoration:underline">github.com/emmm00/YYsend</a></div></div>
          </div>
        </div>
      </div>
    </aside>

    <!-- ===== 电脑备份页（与「传输文件」并列的一级页面，非弹窗） ===== -->
    <div id="backupPage">
      <iframe id="backupFrame" src="/backup" title="电脑备份"></iframe>
    </div>

  </div>
</div>

<div id="toast"></div>

<script>
(function(){
'use strict';

// ============ 小工具 ============
function $(id){ return document.getElementById(id); }
function esc(s){
  return String(s==null?'':s).replace(/[&<>"']/g, function(c){
    return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c];
  });
}
function fmtBytes(b){
  if(!b || b<0){ b=0; }
  var mb = b/1048576;
  if(mb >= 1024){ return (mb/1024).toFixed(2)+' GB'; }
  if(mb >= 100){ return mb.toFixed(0)+' MB'; }
  return mb.toFixed(1)+' MB';
}
function fmtSpeed(bps){
  if(!bps || bps<0){ bps=0; }
  var mb = bps/1048576;
  return mb >= 100 ? mb.toFixed(0) : mb.toFixed(1);
}
function fmtEta(sec){
  if(!isFinite(sec) || sec<=0){ return '--'; }
  if(sec < 1){ return '马上'; }
  if(sec < 60){ return Math.ceil(sec)+' 秒'; }
  if(sec < 3600){ return Math.floor(sec/60)+' 分 '+Math.ceil(sec%60)+' 秒'; }
  return Math.floor(sec/3600)+' 时 '+Math.floor((sec%3600)/60)+' 分';
}
function ago(ms){
  if(!ms){ return ''; }
  var d = Date.now() - ms;
  if(d < 60000){ return '刚刚'; }
  if(d < 3600000){ return Math.floor(d/60000)+' 分钟前'; }
  if(d < 86400000){ return Math.floor(d/3600000)+' 小时前'; }
  var dt = new Date(ms);
  return (dt.getMonth()+1)+'/'+dt.getDate()+' '+('0'+dt.getHours()).slice(-2)+':'+('0'+dt.getMinutes()).slice(-2);
}
function baseName(p){
  var i = Math.max(p.lastIndexOf('\\'), p.lastIndexOf('/'));
  return i >= 0 ? p.slice(i+1) : p;
}
function dirName(p){
  var i = Math.max(p.lastIndexOf('\\'), p.lastIndexOf('/'));
  return i >= 0 ? p.slice(0, i) : '';
}

// 内容没变就不碰 DOM。轮询每 700ms 跑一次，不加这层的话入场动画会被反复重播，
// hover 状态和滚动位置也会跟着被重置。
function setHTML(el, html){
  if(el.__h === html){ return false; }
  el.__h = html;
  el.innerHTML = html;
  return true;
}

// 数字滚动。el.__v 记的是当前目标值，el.__tk 用来作废上一段还没播完的动画。
function tweenNum(el, to, fmt, dur){
  if(!el){ return; }
  var from = (el.__v === undefined) ? to : el.__v;
  el.__v = to;
  if(from === to){ el.textContent = fmt(to); return; }
  var token = (el.__tk = (el.__tk || 0) + 1);
  var t0 = performance.now();
  dur = dur || 420;
  function step(now){
    if(el.__tk !== token){ return; }
    var k = Math.min(1, (now - t0)/dur);
    var e = 1 - Math.pow(1-k, 3);
    el.textContent = fmt(from + (to-from)*e);
    if(k < 1){ requestAnimationFrame(step); }
  }
  requestAnimationFrame(step);
}

var toastTimer = null;
function toast(msg, kind, ms){
  var t = $('toast');
  t.textContent = msg;
  t.className = 'on' + (kind==='good'?' good':(kind==='bad'?' bad':''));
  if(toastTimer){ clearTimeout(toastTimer); }
  toastTimer = setTimeout(function(){ t.className=''; }, ms || 2600);
}
window.toast = toast;

function post(o){
  try{
    if(window.chrome && window.chrome.webview){ window.chrome.webview.postMessage(JSON.stringify(o)); }
  }catch(e){}
}

var IC = {
  win:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="4" width="20" height="13" rx="2"/><path d="M8 21h8"/><path d="M12 17v4"/></svg>',
  phone:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="2" width="12" height="20" rx="3"/><path d="M11 18h2"/></svg>',
  file:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><path d="M14 2v6h6"/></svg>',
  x:'<svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"><path d="M2.5 2.5l7 7M9.5 2.5l-7 7"/></svg>',
  folder:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>'
};

// ============ 状态 ============
var S = { peers:[], jobs:[], lastRecv:null, cfg:{}, localIPs:[], busy:false };
var selAddr = '';
var selName = '';
var selIps = [];
var paths = [];
var histFilter = 'all';
var histData = [];
var histShown = [];
var xfer = false;
var xferKind = 'send';
var lanes = 8;
var lanesTouched = false;
var histSpeed = { send:[], recv:[] };

// ============ 速度曲线 ============
function drawChart(arr){
  var cv = $('xChart');
  if(!cv){ return null; }
  var dpr = window.devicePixelRatio || 1;
  var w = cv.clientWidth, h = cv.clientHeight;
  if(w <= 0 || h <= 0){ return null; }
  if(cv.width !== Math.round(w*dpr) || cv.height !== Math.round(h*dpr)){
    cv.width = Math.round(w*dpr);
    cv.height = Math.round(h*dpr);
  }
  var ctx = cv.getContext('2d');
  ctx.setTransform(dpr,0,0,dpr,0,0);
  ctx.clearRect(0,0,w,h);

  var acc = xferKind === 'recv' ? '#60A5FA' : '#2DD4BF';
  ctx.strokeStyle = 'rgba(255,255,255,.06)';
  ctx.lineWidth = 1;
  for(var g=0; g<3; g++){
    var gy = Math.round(h*g/2) + .5;
    ctx.beginPath(); ctx.moveTo(0, gy); ctx.lineTo(w, gy); ctx.stroke();
  }
  if(!arr || arr.length < 2){
    ctx.fillStyle = 'rgba(124,136,152,.9)';
    ctx.font = '13.5px "Segoe UI Variable Text","Microsoft YaHei UI",sans-serif';
    ctx.textAlign = 'center';
    ctx.fillText('正在采集中…', w/2, h/2+5);
    return null;
  }
  var peak = 0, sum = 0, cnt = 0, i;
  for(i=0;i<arr.length;i++){
    if(arr[i]>peak){ peak=arr[i]; }
    // 平均只算有速度的采样，空闲/未起速的 0 采样不算进均值。
    if(arr[i]>0){ sum += arr[i]; cnt++; }
  }
  var avg = cnt>0 ? sum/cnt : 0;
  if(peak <= 0){ peak = 1; }

  var pad = 12, usableH = h - pad*2;
  var stepX = arr.length > 1 ? w/(arr.length-1) : w;
  function py(v){ return pad + usableH*(1 - Math.min(1, v/peak)); }

  var grad = ctx.createLinearGradient(0,0,0,h);
  grad.addColorStop(0, acc+'40');
  grad.addColorStop(1, acc+'00');
  ctx.beginPath();
  ctx.moveTo(0, py(arr[0]));
  for(i=1;i<arr.length;i++){ ctx.lineTo(i*stepX, py(arr[i])); }
  ctx.lineTo(w, h);
  ctx.lineTo(0, h);
  ctx.closePath();
  ctx.fillStyle = grad; ctx.fill();

  ctx.setLineDash([3,4]);
  ctx.strokeStyle = acc+'70'; ctx.lineWidth = 1;
  ctx.beginPath(); ctx.moveTo(0, Math.round(py(avg))+.5); ctx.lineTo(w, Math.round(py(avg))+.5); ctx.stroke();
  ctx.setLineDash([]);

  ctx.beginPath();
  ctx.moveTo(0, py(arr[0]));
  for(i=1;i<arr.length;i++){ ctx.lineTo(i*stepX, py(arr[i])); }
  ctx.strokeStyle = acc; ctx.lineWidth = 2.4;
  ctx.lineJoin = 'round'; ctx.lineCap = 'round';
  ctx.shadowColor = acc; ctx.shadowBlur = 12;
  ctx.stroke();
  ctx.shadowBlur = 0;

  return {peak:peak, avg:avg};
}

// ============ 设备 ============
function renderPeers(){
  var box = $('peerList');
  var sub = $('peerSub');
  var peers = S.peers || [];
  if(peers.length === 0){
    sub.textContent = S.discRounds > 0 ? ('已搜 '+(S.discRounds*2)+' 轮，没找到') : '正在搜索…';
    setHTML(box, '<div class="empty"><div class="et">附近没有设备</div>'+
      '<div class="es">让对方也打开 YYsend，或点右上角刷新</div></div>');
    return;
  }
  sub.textContent = peers.length + ' 台在线';
  var h = '';
  for(var i=0;i<peers.length;i++){
    var p = peers[i];
    var addr = p.addr || (p.ip + ':' + p.port);
    var nm = p.name || '未知设备';
    var typ = (p.type && p.type !== 'android' && p.type !== 'win') ? p.type : '';
    var port = p.port || 42990;
    var full = [];
    if(p.ips && p.ips.length){ for(var k=0;k<p.ips.length;k++){ full.push(p.ips[k] + ':' + port); } }
    if(full.indexOf(addr) < 0){ full.unshift(addr); }
    var chTag = full.length > 1 ? ' · ' + full.length + ' 条通道' : '';
    var sel = (addr === selAddr) ? ' sel' : '';
    h += '<div class="peer in'+sel+'" style="animation-delay:'+Math.min(i*45, 320)+'ms" data-addr="'+esc(addr)+'" data-name="'+esc(nm)+'" data-addrs="'+esc(full.join(','))+'">'+
      '<div class="ico">'+(p.type==='android'?IC.phone:IC.win)+'</div>'+
      '<div class="txt"><div class="nm">'+esc(nm)+'</div>'+
      '<div class="ad mono">'+esc(addr)+(typ?' · '+esc(typ):'')+chTag+'</div></div>'+
      '<div class="pick"></div></div>';
  }
  setHTML(box, h);
}

// ============ 文件 ============
function renderFiles(){
  var box = $('fileList');
  $('pickSub').textContent = paths.length ? (paths.length + ' 项待发送') : '还没选文件';
  $('dropzone').classList.toggle('compact', paths.length > 0);
  $('btnClear').style.visibility = paths.length ? '' : 'hidden';
  if(!paths.length){
    box.style.display = 'none';
    setHTML(box, '');
    syncSend();
    return;
  }
  box.style.display = '';
  var h = '';
  for(var i=0;i<paths.length;i++){
    h += '<div class="fitem in" style="animation-delay:'+Math.min(i*35, 260)+'ms"><div class="fico">'+IC.file+'</div>'+
      '<div class="fmeta"><div class="fn">'+esc(baseName(paths[i]))+'</div>'+
      '<div class="fp mono">'+esc(dirName(paths[i]))+'</div></div>'+
      '<button class="fx locate" data-locate="'+i+'" title="打开文件所在位置">'+IC.folder+'</button>'+
      '<button class="fx" data-i="'+i+'" title="移除">'+IC.x+'</button></div>';
  }
  setHTML(box, h);
  syncSend();
}
function addPaths(list){
  if(!list || !list.length){ return 0; }
  var added = 0;
  for(var i=0;i<list.length;i++){
    var s = String(list[i]).trim();
    if(s && paths.indexOf(s) < 0){ paths.push(s); added++; }
  }
  if(added){ renderFiles(); }
  return added;
}
window.addPaths = addPaths;

function setLanes(v, quiet){
  v = parseInt(v, 10) || 8;
  lanes = v;
  $('lanesText').textContent = v + ' 条';
  var bs = document.querySelectorAll('#lanesMenu button');
  for(var i=0;i<bs.length;i++){
    bs[i].classList.toggle('on', parseInt(bs[i].getAttribute('data-v'), 10) === v);
  }
  if(!quiet){ lanesTouched = true; saveConfig({lanes:v}, true); }
}
function toggleLanesMenu(on){
  var el = $('optLanes');
  el.classList.toggle('open', (on === undefined) ? !el.classList.contains('open') : !!on);
}

function syncSend(){
  var hasDev = !!selAddr, hasFile = paths.length > 0;
  $('btnSend').disabled = !(hasDev && hasFile);
  var hint = $('sendHint');
  if(!hasDev && !hasFile){ hint.textContent = '先选设备和文件'; }
  else if(!hasDev){ hint.textContent = '还差一台接收设备'; }
  else if(!hasFile){ hint.textContent = '还差要发的东西'; }
  else { hint.textContent = '发给 ' + (selName || selAddr) + ' · ' + paths.length + ' 项'; }
}

// ============ 发送 ============
function doSend(){
  if(!paths.length){ toast('先选要发的东西', 'bad'); return; }
  if(!selAddr){ toast('先选一台接收设备', 'bad'); return; }
  var addrs = selIps && selIps.length ? selIps.slice() : [];
  if(selAddr && addrs.indexOf(selAddr) < 0){ addrs.push(selAddr); }
    var body = {
    addr: selAddr,
    addrs: addrs,
    usb: true,
    paths: paths.slice(),
    lanes: lanes,
      strict: $('optStrict').classList.contains('on')
  };
  $('btnSend').disabled = true;
  fetch('/api/send', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)})
    .then(function(r){ return r.json(); })
    .then(function(d){
      syncSend();
      if(d && d.error){ toast('发送失败：' + d.error, 'bad'); return; }
      var n = (d && d.channels) ? d.channels.length : addrs.length;
      toast(n > 1 ? ('开始发送，' + n + ' 条通道同时传') : '开始发送了', 'good');
      histSpeed.send.length = 0;
      setXfer('send', true);
      poll();
    })
    .catch(function(){ syncSend(); toast('发送失败', 'bad'); });
}

// ============ 传输视图 ============
function setXfer(kind, on){
  xferKind = kind || 'send';
  xfer = !!on;
  $('app').classList.toggle('xfer', xfer);
  var tag = $('xTag');
  if(xferKind === 'recv'){
    tag.className = 'xtag recv';
    $('xTagText').textContent = '接收中';
    $('btnCancelJob').style.display = 'none';
  } else {
    tag.className = 'xtag send';
    $('xTagText').textContent = '发送中';
    $('btnCancelJob').style.display = '';
  }
  $('xCh').textContent = selIps && selIps.length > 1 ? String(selIps.length) : '1';
  drawChart(histSpeed[xferKind]);
}

function activeJob(){
  var jobs = S.jobs || [], j = null;
  for(var i=0;i<jobs.length;i++){
    var st = jobs[i].state || jobs[i].State;
    if(st === 'sending' || st === 'walking'){
      if(!j || jobs[i].id > j.id){ j = jobs[i]; }
    }
  }
  return j;
}

function renderXfer(){
  if(!xfer){ return; }
  var sp = 0, usbSp = 0, sp24 = 0, sp5 = 0, done = 0, total = 0, moved = 0, totalB = 0, peer = '';
  if(xferKind === 'send'){
    var j = activeJob();
    if(!j){ setXfer('send', false); histSpeed.send.length = 0; syncSend(); return; }
    var st = j.stats || j.Stats || {};
    sp = st.speedBps || 0; done = st.doneFiles || 0; total = st.totalFiles || 0;
    usbSp = st.usbSpeedBps || 0; sp24 = st.wifi24SpeedBps || 0; sp5 = st.wifi5SpeedBps || 0;
    moved = st.sentBytes || 0; totalB = st.totalBytes || 0;
    peer = j.peer || j.Peer || selName || selAddr;
  } else {
    var lr = S.lastRecv || {};
    var rs = lr.stats || lr.Stats || {};
    sp = rs.speedBps || 0; done = rs.doneFiles || 0; total = rs.totalFiles || 0;
    usbSp = rs.usbSpeedBps || 0; sp24 = rs.wifi24SpeedBps || 0; sp5 = rs.wifi5SpeedBps || 0;
    moved = rs.sentBytes || 0; totalB = rs.totalBytes || 0;
    peer = lr.peer || lr.rootName || '';
  }
  $('xPeer').textContent = peer || '--';
  tweenNum($('xSpeed'), sp/1048576, function(v){ return v >= 100 ? v.toFixed(0) : v.toFixed(1); });
  tweenNum($('xUsbSpeed'), usbSp/1048576, function(v){ return v >= 100 ? v.toFixed(0) : v.toFixed(1); });
  tweenNum($('x24Speed'), sp24/1048576, function(v){ return v >= 100 ? v.toFixed(0) : v.toFixed(1); });
  tweenNum($('x5Speed'), sp5/1048576, function(v){ return v >= 100 ? v.toFixed(0) : v.toFixed(1); });
  tweenNum($('xBytes'), moved/1048576, function(v){ return v >= 1024 ? (v/1024).toFixed(2)+' GB' : (v >= 100 ? v.toFixed(0)+' MB' : v.toFixed(1)+' MB'); });
  $('xFiles').textContent = done + ' / ' + total;
  var pct = totalB > 0 ? Math.min(100, moved*100/totalB) : 0;
  $('xBar').style.width = pct.toFixed(1) + '%';
  tweenNum($('xPct'), pct, function(v){ return v.toFixed(v >= 99.95 ? 0 : 1) + '%'; });

  var arr = histSpeed[xferKind];
  arr.push(sp/1048576);
  while(arr.length > 120){ arr.shift(); }
  var r = drawChart(arr);
  if(r){
    tweenNum($('xPeak'), r.peak, function(v){ return v.toFixed(1); });
    tweenNum($('xAvg'), r.avg, function(v){ return v.toFixed(1); });
    $('xEta').textContent = '剩余 ' + ((r.avg > 0.05) ? fmtEta((totalB - moved)/(r.avg*1048576)) : '--');
  } else {
    $('xPeak').textContent = '0.0';
    $('xAvg').textContent = '0.0';
    $('xEta').textContent = '剩余 --';
  }
}

// ============ 接收状态 ============
function renderLive(){
  var j = activeJob();
  var on = !!j && !xfer;
  $('live').classList.toggle('on', on);
  if(!on){ return; }
  var st = j.stats || j.Stats || {};
  var moved = st.sentBytes || 0, totalB = st.totalBytes || 0;
  var pct = totalB > 0 ? Math.min(100, moved*100/totalB) : 0;
  $('liveText').textContent = '正在发送 · ' + (j.peer || j.Peer || selName || selAddr) + ' · ' + pct.toFixed(0) + '%';
  $('liveBar').style.width = pct.toFixed(1) + '%';
}

function renderRecv(){
  var c = S.cfg || {};
  var lr = S.lastRecv;
  var busy = !!S.busy;
  var phase = lr ? (lr.phase || '') : '';
  var active = (phase === 'receiving' || phase === 'offer') && busy;

  // 「自动接受」关着时 phase=offer 且 busy=false：显示确认条等用户点。
  var offering = phase === 'offer' && !busy;
  $('offer').classList.toggle('on', offering);
  if(offering && lr){
    $('offerText').textContent = '「' + (lr.peer || '未知设备') + '」想发送「' +
      (lr.rootName || '文件') + '」 · ' + (lr.files || 0) + ' 个文件 · ' + fmtBytes(lr.bytes || 0);
  }

  var pill = $('statusPill');
  pill.classList.toggle('live', active);
  if(active){ $('statusText').textContent = '接收中 · ' + (lr.peer || lr.rootName || ''); }
  else if(offering){ $('statusText').textContent = '等待确认 · ' + (lr.peer || ''); }
  else if(phase === 'done'){ $('statusText').textContent = '接收 · 刚完成'; }
  else if(phase === 'canceled'){ $('statusText').textContent = '接收 · 已中断'; }
  else if(phase === 'declined'){ $('statusText').textContent = '接收 · 已拒绝'; }
  else { $('statusText').textContent = '接收 · 空闲'; }

  if(active && !xfer){ histSpeed.recv.length = 0; setXfer('recv', true); }
  if(!active && xfer && xferKind === 'recv'){ setXfer('recv', false); histSpeed.recv.length = 0; }

  $('recvDir').textContent = c.receiveDir || '--';
  $('myName').textContent = c.name || '--';
  $('myIPs').textContent = (S.localIPs && S.localIPs.length) ? S.localIPs.join('   ') : '--';
  $('myPort').textContent = S.recvAddr || (':' + (c.port || 42990));
  $('usbState').textContent = S.usbReverse
    ? ('已连通（设备侧 127.0.0.1:' + S.usbDevPort + '）')
    : ('未连接' + (S.usbReverseError ? '：' + S.usbReverseError : ''));

  var canLocate = !!lr && (phase === 'done' || phase === 'canceled') && !!(lr.rootName || c.receiveDir);
  $('btnLocateLatest').style.display = canLocate ? '' : 'none';
  var box = $('recvLast');
  if(lr && (phase === 'done' || phase === 'canceled' || phase === 'declined')){
    var st = lr.stats || lr.Stats || {};
    var nm = lr.rootName || lr.peer || '(未知)';
    var nf = (phase === 'declined') ? (lr.files || 0) : (st.doneFiles || 0);
    var nb = (phase === 'declined') ? (lr.bytes || 0) : (st.sentBytes || 0);
    setHTML(box, '<div class="hrow" style="padding-left:0;padding-right:0;border-bottom:0">'+
      '<div class="ar down">&#8595;</div>'+
      '<div class="tx"><div class="t1">'+esc(nm)+'</div>'+
      '<div class="t2">'+esc(nf+' 个文件 · '+fmtBytes(nb))+'</div></div>'+
      '<div class="tm">'+esc(phase==='done'?'完成':(phase==='declined'?'已拒绝':'中断'))+'</div>'+
      ((phase === 'done' || phase === 'canceled') ? '<button class="ibtn" data-locate-latest="1" title="打开文件所在位置">'+IC.folder+'</button>' : '')+
      '</div>');
  } else if(!lr){
    setHTML(box, '<span class="note">还没有接收记录</span>');
  }
}

// 入站确认：把用户的选择告诉 Go 侧挂起的 OnOffer。
function decideOffer(accept){
  $('btnOfferAccept').disabled = true;
  $('btnOfferReject').disabled = true;
  fetch('/api/recv/offer', {method:'POST', headers:{'Content-Type':'application/json'},
      body:JSON.stringify({accept:!!accept})})
    .then(function(r){ return r.json(); })
    .then(function(d){
      $('btnOfferAccept').disabled = false;
      $('btnOfferReject').disabled = false;
      if(d && d.ok){ toast(accept ? '已同意，开始接收' : '已拒绝', accept ? 'good' : '', 2500); }
      else { toast('确认失败：' + ((d && d.error) || '未知错误'), 'bad'); }
      poll();
    })
    .catch(function(){
      $('btnOfferAccept').disabled = false;
      $('btnOfferReject').disabled = false;
      toast('确认失败', 'bad');
    });
}

function locateFile(path, fallbackDir){
  fetch('/api/open-file', {method:'POST', headers:{'Content-Type':'application/json'},
      body:JSON.stringify({path: path || '', fallbackDir: fallbackDir || ''})})
    .then(function(r){ return r.json(); })
    .then(function(d){
      if(d && d.ok){ toast('已在资源管理器中打开所在位置', 'good'); }
      else if(d && d.blocked){ toast('当前权限下打不开资源管理器，点「一键修复」或重启并同意授权即可', 'bad', 6000); }
      else { toast((d && d.error) || '打开失败', 'bad'); }
    }).catch(function(){ toast('打开失败', 'bad'); });
}

function joinWin(dir, name){
  if(!name){ return dir || ''; }
  if(!dir){ return name; }
  return String(dir).replace(/[\\/]+$/, '') + '\\' + String(name).replace(/^[\\/]+/, '');
}

function locateLatestRecv(){
  var lr = S.lastRecv || {};
  var c = S.cfg || {};
  var dir = c.receiveDir || '';
  locateFile(joinWin(dir, lr.rootName || ''), dir);
}

// ============ 历史 ============
function loadHistory(){
  fetch('/api/history').then(function(r){ return r.json(); }).then(function(d){
    histData = d.entries || [];
    renderHistory();
  }).catch(function(){});
}
function renderHistory(){
  var q = ($('histSearch').value || '').trim().toLowerCase();
  var list = histData.filter(function(e){
    if(histFilter !== 'all' && e.kind !== histFilter){ return false; }
    if(!q){ return true; }
    return ((e.rootName||'') + ' ' + (e.peer||'') + ' ' + (e.addr||'')).toLowerCase().indexOf(q) >= 0;
  });
  histShown = list;
  $('histSub').textContent = list.length + ' / ' + histData.length + ' 条';
  var box = $('histList');
  if(!list.length){
    setHTML(box, '<div class="empty"><div class="et">'+(histData.length ? '没有匹配的记录' : '还没有传输记录')+'</div>'+
      '<div class="es">'+(histData.length ? '换个关键词试试' : '传过一次就会记在这里')+'</div></div>');
    return;
  }
  var h = '';
  for(var i=0;i<list.length;i++){
    var e = list[i];
    var up = e.kind === 'send';
    var nm = e.rootName || e.peer || '(未知)';
    var line = e.ok ? (e.files + ' 个文件 · ' + fmtBytes(e.bytes) + ' · ' + (e.avgMBps||0).toFixed(1) + ' MB/s')
                    : (e.files + ' 个文件 · 失败');
    var canLoc = up ? !!(e.paths && e.paths.length) : !!((e.dir || (S.cfg && S.cfg.receiveDir)) || e.rootName);
    h += '<div class="hrow in" style="animation-delay:'+Math.min(i*28, 240)+'ms"><div class="ar '+(up?'up':'down')+'">'+(up?'&#8593;':'&#8595;')+'</div>'+
      '<div class="tx"><div class="t1">'+esc(nm)+'</div><div class="t2">'+esc(line)+'</div></div>'+
      '<div class="tm">'+esc(ago(e.at))+'</div>'+
      (canLoc ? '<button class="ibtn" data-histloc="'+i+'" title="打开文件所在位置">'+IC.folder+'</button>' : '')+
      '</div>';
  }
  setHTML(box, h);
}

// ============ 设置 ============
var THEME_NAMES = {ocean:'深海青', violet:'暗夜紫', ember:'暖阳橙', forest:'墨林绿', graphite:'石墨灰'};
function applyTheme(id){
  if(!THEME_NAMES[id]){ id = 'ocean'; }
  if(document.body.getAttribute('data-theme') !== id){ document.body.setAttribute('data-theme', id); }
  var bs = document.querySelectorAll('#themePicker .thsw');
  for(var i=0;i<bs.length;i++){
    bs[i].classList.toggle('on', bs[i].getAttribute('data-theme') === id);
  }
}

function saveConfig(patch, quiet, fromForm){
  var c = S.cfg || {};
  // 基线永远取「当前已知配置 + patch」，不要盲读设置面板里的 DOM ——
  // 面板没打开过时 swAuto 等开关还是默认关闭状态，会把 autoAccept 覆盖成 false，
  // 之后手机发来的文件全部被「静默拒绝」（发送端报 receiver declined）。
  var body = {
    name: (patch && patch.name !== undefined) ? patch.name : (c.name || ''),
    port: (patch && patch.port !== undefined) ? patch.port : (c.port || 42990),
  lanes: (patch && patch.lanes !== undefined) ? patch.lanes : (c.lanes || lanes || 8),
    strictHash: (patch && patch.strictHash !== undefined) ? patch.strictHash : !!c.strictHash,
    usbChannel: true,
    autoAccept: (patch && patch.autoAccept !== undefined) ? patch.autoAccept : (c.autoAccept !== false),
    receiveDir: (patch && patch.receiveDir !== undefined) ? patch.receiveDir : (c.receiveDir || ''),
    theme: (patch && patch.theme !== undefined) ? patch.theme : (c.theme || 'ocean')
  };
  if(fromForm){
    // 设置面板「保存设置」：以面板里实际编辑的值为准。
    if(!patch || patch.name === undefined){ body.name = $('setName').value.trim(); }
    if(!patch || patch.port === undefined){ body.port = parseInt($('setPort').value, 10) || 42990; }
    if(!patch || patch.receiveDir === undefined){ body.receiveDir = $('setDir').value; }
    if(!patch || patch.autoAccept === undefined){ body.autoAccept = $('swAuto').classList.contains('on'); }
  }
  if(patch){ for(var k in patch){ body[k] = patch[k]; } }
  fetch('/api/config', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)})
    .then(function(r){ return r.json(); })
    .then(function(d){
      if(d && !d.ok && d.error !== undefined){ if(!quiet){ toast('保存失败：' + (d.error||''), 'bad'); } return; }
      S.cfg = body;
      if(quiet){ return; }
      if(d && d.ok === false){ toast('保存失败：' + (d.error||''), 'bad'); }
      else { toast('设置已保存', 'good'); }
    })
    .catch(function(){ if(!quiet){ toast('保存失败', 'bad'); } });
}

function fillSettings(){
  var c = S.cfg || {};
  $('setName').value = c.name || '';
  $('setPort').value = c.port || 42990;
  $('setDir').value = c.receiveDir || '';
  $('swAuto').classList.toggle('on', c.autoAccept !== false);
  $('optStrict').classList.toggle('on', !!c.strictHash);
  applyTheme(c.theme || 'ocean');
  setLanes(c.lanes || 8, true);
  $('aboutVer').textContent = 'YYsend ' + (S.version || '1.0.0');
  $('aboutWeb').textContent = 'http://' + ((S.localIPs && S.localIPs[0]) ? S.localIPs[0] : '127.0.0.1') + ':' + (c.webPort || 42980);
}

// ============ 侧栏 ============
function openSheet(name){
  var ss = document.querySelectorAll('.sheet');
  for(var i=0;i<ss.length;i++){ ss[i].classList.toggle('on', ss[i].id === 'sheet-' + name); }
  $('mask').className = 'on';
  if(name === 'hist'){ loadHistory(); }
  if(name === 'set'){ fillSettings(); }
}
function closeSheets(){
  var ss = document.querySelectorAll('.sheet');
  for(var i=0;i<ss.length;i++){ ss[i].classList.remove('on'); }
  $('mask').className = '';
}

// ============ 连接状态条 ============
function renderLinkStatus(){
  var box = $('linkChips');
  if(!box || !S){ return; }
  var ls = S.linkStatus || {};
  var usb = !!(ls.usbConnected || ls.usb);
  var h = '<span class="lchip ' + (usb ? 'ok' : 'off') + '"><i></i>USB ' + (usb ? '已连接' : '未连接');
  if(usb && ls.usbSerials && ls.usbSerials.length){ h += ' · ' + esc(ls.usbSerials[0]); }
  h += '</span>';
  var ws = ls.wifi || [];
  if(!ws.length){
    h += '<span class="lchip off"><i></i>WiFi 未连接</span>';
  } else {
    var slowRate = 0;
    for(var i=0;i<ws.length;i++){
      var w = ws[i];
      var band = w.band || '频段未知';
      var rate = Number(w.rateMbps) || 0;
      var slow = rate > 0 && rate < 400;
      if(slow){ slowRate = rate; }
      h += '<span class="lchip ' + (slow ? 'warn' : 'ok') + '"><i></i>WiFi ' + esc(band);
      if(w.channel){ h += ' · 信道 ' + w.channel; }
      if(rate > 0){ h += ' · ' + rate + ' Mbps'; }
      if(w.ip){ h += ' · ' + esc(w.ip); }
      h += '</span>';
    }
    if(slowRate > 0){
      h += '<span class="lchip warn"><i></i>WiFi 较慢（' + slowRate + ' Mbps），建议手机开热点直连（局域网互传不消耗流量，手机连着校园网时也能开热点）</span>';
    }
  }
  box.innerHTML = h;
}

// ============ 轮询 ============
var polling = false;
function poll(){
  if(polling){ return; }
  polling = true;
  fetch('/api/state').then(function(r){ return r.json(); }).then(function(d){
    S = d;
    S.cfg = d.config || {};
    if(d.pendingPaths && d.pendingPaths.length){
      var nAdded = addPaths(d.pendingPaths);
      fetch('/api/open-paths/ack', {method:'POST'}).catch(function(){});
      if(nAdded){ toast('已加入发送列表（' + nAdded + ' 项）', 'good'); }
    }
    applyTheme(S.cfg.theme || 'ocean');
    renderLinkStatus();
    renderPeers();
    renderRecv();
    renderXfer();
    renderLive();
  if(!lanesTouched){ setLanes(S.cfg.lanes || 8, true); }
    if($('sheet-set').classList.contains('on')){ fillSettings(); }
    polling = false;
  }).catch(function(){ polling = false; });
}

// ============ 事件绑定 ============
function bind(){
  // 标题栏：按钮交给 Go，空白处拖动窗口
  var tbs = document.querySelectorAll('.wbtn');
  for(var i=0;i<tbs.length;i++){
    tbs[i].addEventListener('click', function(){ post({cmd:this.getAttribute('data-cmd')}); });
  }
  $('titlebar').addEventListener('dblclick', function(e){
    if(e.target.closest('button')){ return; }
    post({cmd:'maximize'});
  });
  var dragging = false;
  $('titlebar').addEventListener('mousedown', function(e){
    if(e.button !== 0){ return; }
    if(e.target.closest('button')){ return; }
    dragging = true;
    post({cmd:'dragstart'});
    e.preventDefault();
  });
  window.addEventListener('mousemove', function(){ if(dragging){ post({cmd:'dragmove'}); } });
  window.addEventListener('mouseup', function(){
    if(!dragging){ return; }
    dragging = false;
    post({cmd:'dragend'});
  });

  // 窗口边缘缩放：WebView2 铺满整个窗口，鼠标在边缘按下的是页面。
  // 页面检测到窗口边缘/四角后通知宿主，由宿主发起系统原生缩放循环（不留任何边框/白边）。
  var EDGE = 6;
  function edgeAt(e){
    var x = e.clientX, y = e.clientY, w = window.innerWidth, h = window.innerHeight;
    var l = x < EDGE, r = x > w - EDGE, t = y < EDGE, b = y > h - EDGE;
    if(t && l){ return 'top-left'; }
    if(t && r){ return 'top-right'; }
    if(b && l){ return 'bottom-left'; }
    if(b && r){ return 'bottom-right'; }
    if(l){ return 'left'; }
    if(r){ return 'right'; }
    if(t){ return 'top'; }
    if(b){ return 'bottom'; }
    return '';
  }
  var edgeCursor = {
    left:'ew-resize', right:'ew-resize', top:'ns-resize', bottom:'ns-resize',
    'top-left':'nwse-resize', 'top-right':'nesw-resize',
    'bottom-left':'nesw-resize', 'bottom-right':'nwse-resize'
  };
  window.addEventListener('mousemove', function(e){
    if(dragging){ return; }
    var ed = edgeAt(e);
    document.documentElement.style.cursor = ed ? edgeCursor[ed] : '';
    document.body.style.cursor = ed ? edgeCursor[ed] : '';
  }, true);
  window.addEventListener('mousedown', function(e){
    if(e.button !== 0){ return; }
    var ed = edgeAt(e);
    if(!ed){ return; }
    post({cmd:'resize', arg:ed});
    e.preventDefault();
    e.stopPropagation();
  }, true);

  // 侧栏 / 备份页上下文按钮
  function backupActive(){ var bp = $('backupPage'); return !!(bp && bp.classList.contains('on')); }
  function backupTab(tab){
    if(!backupActive()) showPage('backup');
    var f = $('backupFrame');
    if(f && f.contentWindow){ f.contentWindow.postMessage({type:'yy-tab', tab:tab}, '*'); }
  }
  $('btnHist').addEventListener('click', function(){
    if(backupActive()){ backupTab('history'); return; }
    openSheet('hist');
  });
  $('btnGitHub').addEventListener('click', function(){ fetch('/api/open-github', {method:'POST'}); });
  $('lnkGitHub').addEventListener('click', function(e){ e.preventDefault(); fetch('/api/open-github', {method:'POST'}); });
  $('btnSet').addEventListener('click', function(){
    if(backupActive()){ backupTab('settings'); return; }
    openSheet('set');
  });
  // 顶部「接收与本机」图标已移除；点接收状态胶囊仍可打开接收目录/设备名等设置。
  $('statusPill').addEventListener('click', function(){ if(!backupActive()) openSheet('recv'); });
 // 一级页面切换：传输文件 <-> 电脑备份（同一个窗口内，不是弹窗/抽屉）
 function showPage(p){
   var bak = p === 'backup';
   var bp = $('backupPage'); if(bp) bp.classList.toggle('on', bak);
   var mn = $('main'); if(mn) mn.style.display = bak ? 'none' : '';
   var lb = $('linkbar'); if(lb) lb.style.display = bak ? 'none' : '';
   var lv = $('live'); if(lv) lv.style.display = bak ? 'none' : '';
   var tt = $('tabTransfer'); if(tt) tt.classList.toggle('on', !bak);
   var tb = $('tabBackup'); if(tb) tb.classList.toggle('on', bak);
   if(bak){ try { closeSheets(); } catch(_) {} }
   var th = $('btnHist'), ts = $('btnSet');
   if(th) th.title = bak ? '备份和恢复的历史' : '传输记录';
   if(ts) ts.title = bak ? '备份设置' : '设置';
 }
 $('tabTransfer').addEventListener('click', function(){ showPage('transfer'); });
 $('tabBackup').addEventListener('click', function(){ showPage('backup'); });
  var closers = document.querySelectorAll('[data-close]');
  for(var d=0;d<closers.length;d++){ closers[d].addEventListener('click', closeSheets); }
  $('mask').addEventListener('click', closeSheets);
  document.addEventListener('keydown', function(e){
    if(e.key !== 'Escape'){ return; }
    if($('optLanes').classList.contains('open')){ toggleLanesMenu(false); return; }
    closeSheets();
  });

  // 设备
  $('peerList').addEventListener('click', function(e){
    var el = e.target.closest('.peer');
    if(!el){ return; }
    selAddr = el.getAttribute('data-addr');
    selName = el.getAttribute('data-name') || '';
    var raw = el.getAttribute('data-addrs') || '';
    selIps = raw ? raw.split(',').filter(function(x){ return !!x; }) : [];
    renderPeers();
    syncSend();
  });
  $('btnRefresh').addEventListener('click', function(){
    fetch('/api/refresh', {method:'POST'}).catch(function(){});
    toast('正在重新搜索…');
  });
  $('btnUseAddr').addEventListener('click', function(){
    var v = $('manualAddr').value.trim();
    if(!v){ toast('先填个地址', 'bad'); return; }
    if(v.indexOf(':') < 0){ v += ':42990'; }
    selAddr = v; selName = v; selIps = [v];
    renderPeers(); syncSend();
    toast('目标设为 ' + v, 'good');
  });
  $('manualAddr').addEventListener('keydown', function(e){
    if(e.key === 'Enter'){ $('btnUseAddr').click(); }
  });

  // 文件
  $('btnPickFiles').addEventListener('click', function(){
    fetch('/api/pick-files').then(function(r){ return r.json(); }).then(function(d){
      if(d && d.ok && d.paths && d.paths.length){
        var n = addPaths(d.paths);
        toast(n ? ('加了 ' + n + ' 个文件') : '这些文件已经在列表里了', n ? 'good' : '');
      } else if(d && d.error){ toast('打不开选择框：' + d.error, 'bad'); }
    }).catch(function(){ toast('打不开选择框', 'bad'); });
  });
  $('btnPickDir').addEventListener('click', function(){
    fetch('/api/pick-dir').then(function(r){ return r.json(); }).then(function(d){
      if(d && d.ok && d.path){
        var n = addPaths([d.path]);
        toast(n ? '加了一个文件夹' : '这个文件夹已经在列表里了', n ? 'good' : '');
      } else if(d && d.error){ toast('打不开选择框：' + d.error, 'bad'); }
    }).catch(function(){ toast('打不开选择框', 'bad'); });
  });
  $('btnClear').addEventListener('click', function(){ paths = []; renderFiles(); });
  $('fileList').addEventListener('click', function(e){
    var loc = e.target.closest('[data-locate]');
    if(loc){
      var li = parseInt(loc.getAttribute('data-locate'), 10);
      if(paths[li]){ locateFile(paths[li], ''); }
      return;
    }
    var b = e.target.closest('.fx');
    if(!b){ return; }
    paths.splice(parseInt(b.getAttribute('data-i'), 10), 1);
    renderFiles();
  });
  $('recvLast').addEventListener('click', function(e){
    if(!e.target.closest('[data-locate-latest]')){ return; }
    locateLatestRecv();
  });
  $('btnLocateLatest').addEventListener('click', locateLatestRecv);
  $('histList').addEventListener('click', function(e){
    var b = e.target.closest('[data-histloc]');
    if(!b){ return; }
    var en = histShown[parseInt(b.getAttribute('data-histloc'), 10)];
    if(!en){ return; }
    var c = S.cfg || {};
    if(en.kind === 'send'){
      var src = (en.paths && en.paths.length) ? en.paths[0] : '';
      locateFile(src, src ? dirName(src) : '');
    } else {
      var recvDir = en.dir || c.receiveDir || '';
      locateFile(joinWin(recvDir, en.rootName || ''), recvDir);
    }
  });
  function commitPathInput(){
    var v = $('pathInput').value;
    if(!v.trim()){ return; }
    var n = addPaths(v.split(/\r?\n/));
    $('pathInput').value = '';
    if(!n){ toast('这个路径已经在列表里了'); }
  }
  $('pathInput').addEventListener('keydown', function(e){
    if(e.key === 'Enter'){ e.preventDefault(); commitPathInput(); }
  });
  $('pathInput').addEventListener('paste', function(){
    setTimeout(commitPathInput, 0);
  });

  // 参数开关
  $('optStrict').addEventListener('click', function(){
    this.classList.toggle('on');
    saveConfig({strictHash:this.classList.contains('on')}, true);
  });
  $('optLanes').addEventListener('click', function(e){
    if(e.target.closest('#lanesMenu')){ return; }
    toggleLanesMenu();
  });
  $('lanesMenu').addEventListener('click', function(e){
    var b = e.target.closest('button');
    if(!b){ return; }
    setLanes(b.getAttribute('data-v'), false);
    toggleLanesMenu(false);
  });
  document.addEventListener('click', function(e){
    if(!e.target.closest('#optLanes')){ toggleLanesMenu(false); }
  });

  // 发送 / 传输视图
  $('btnSend').addEventListener('click', doSend);
  $('btnXBack').addEventListener('click', function(){ setXfer(xferKind, false); });
  $('btnLive').addEventListener('click', function(){ setXfer('send', true); });
  $('btnCancelJob').addEventListener('click', function(){
    var j = activeJob();
    if(!j){ toast('没有在跑的任务', 'bad'); return; }
    fetch('/api/cancel', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({id:j.id})})
      .then(function(){ toast('已取消，已传的部分会保留', 'good'); });
  });

  // 接收
  $('btnOpenDir').addEventListener('click', function(){
    fetch('/api/open-dir', {method:'POST'}).then(function(r){ return r.json(); }).then(function(d){
      if(d && d.ok){ toast('已在资源管理器中打开', 'good'); }
      else if(d && d.blocked){ toast('当前权限下资源管理器打不开，重启并同意授权即可', 'bad', 6000); }
      else if(d && d.copied){ toast('路径已复制：' + (d.dir||'') + ' —— 粘到资源管理器地址栏回车', 'good', 6000); }
      else { toast((d && d.error) || '打不开接收目录', 'bad'); }
    }).catch(function(e){ toast('打不开接收目录：' + e, 'bad'); });
  });
  $('btnChangeDir').addEventListener('click', function(){
    fetch('/api/pick-recvdir').then(function(r){ return r.json(); }).then(function(d){
      if(d && d.ok){ toast('接收目录已改为 ' + d.dir, 'good'); poll(); }
      else if(d && d.error){ toast('改不了：' + d.error, 'bad'); }
    }).catch(function(){ toast('改不了', 'bad'); });
  });
  $('btnUsbRebuild').addEventListener('click', function(){
    fetch('/api/usb/reverse', {method:'POST'}).then(function(r){ return r.json(); }).then(function(d){
      if(d && d.ok){ toast('USB 通道已重建', 'good'); }
      else { toast('重建失败：' + ((d && d.error) || ''), 'bad'); }
      poll();
    }).catch(function(){ toast('重建失败', 'bad'); });
  });
  $('btnOfferAccept').addEventListener('click', function(){ decideOffer(true); });
  $('btnOfferReject').addEventListener('click', function(){ decideOffer(false); });

  // 历史
  var seg = document.querySelectorAll('#histSeg button');
  for(var k=0;k<seg.length;k++){
    seg[k].addEventListener('click', function(){
      histFilter = this.getAttribute('data-f');
      for(var m=0;m<seg.length;m++){ seg[m].classList.toggle('on', seg[m]===this); }
      renderHistory();
    });
  }
  $('histSearch').addEventListener('input', renderHistory);
  $('btnClearHist').addEventListener('click', function(){
    if(!confirm('清空全部传输记录？这个不影响已传的文件。')){ return; }
    fetch('/api/history', {method:'DELETE'}).then(function(){
      histData = []; renderHistory(); toast('记录清空了', 'good');
    });
  });

  // 设置
  $('themePicker').addEventListener('click', function(e){
    var b = e.target.closest('.thsw');
    if(!b){ return; }
    var id = b.getAttribute('data-theme');
    if(!THEME_NAMES[id]){ return; }
    applyTheme(id);
    if(S.cfg){ S.cfg.theme = id; }
    saveConfig({theme:id}, true);
    toast('主题已切换：' + THEME_NAMES[id], 'good');
  });
  $('btnSave').addEventListener('click', function(){ saveConfig(null, false, true); });
  $('btnSetDir').addEventListener('click', function(){
    fetch('/api/pick-recvdir').then(function(r){ return r.json(); }).then(function(d){
      if(d && d.ok){ $('setDir').value = d.dir; toast('接收目录已改', 'good'); }
      else if(d && d.error){ toast('改不了：' + d.error, 'bad'); }
    }).catch(function(){});
  });
  $('swAuto').addEventListener('click', function(){
    this.classList.toggle('on');
    saveConfig({autoAccept:this.classList.contains('on')}, true);
  });

  // 拖放。三个坑：
  // 1) dragenter 也必须 preventDefault，否则 Chromium 判定页面不接受该类型，drop 不派发。
  // 2) WebView2 的 File 没有 path，只能走 postMessageWithAdditionalObjects 让 Go 侧 get_Path。
  // 3) 拖文件夹时 dataTransfer.files 是空壳，必须提示改用「选择文件夹」按钮。
  var dz = $('dropzone');
  document.addEventListener('dragenter', function(e){ e.preventDefault(); dz.classList.add('drag'); });
  document.addEventListener('dragover', function(e){ e.preventDefault(); try{ e.dataTransfer.dropEffect='copy'; }catch(x){} });
  document.addEventListener('dragleave', function(e){
    if(e.relatedTarget === null){ dz.classList.remove('drag'); }
  });
  document.addEventListener('drop', function(e){
    e.preventDefault();
    dz.classList.remove('drag');
    var files = e.dataTransfer && e.dataTransfer.files;
    if(!files || !files.length){
      toast('拖进来的东西浏览器读不到，请用「选择文件」或「选择文件夹」', 'bad');
      post({cmd:'diag', diag:{tag:'drop-empty'}});
      return;
    }
    var posted = false;
    try{
      if(window.chrome && window.chrome.webview && window.chrome.webview.postMessageWithAdditionalObjects){
        window.chrome.webview.postMessageWithAdditionalObjects(JSON.stringify({cmd:'dropfiles'}), files);
        posted = true;
      }
    }catch(x){}
    post({cmd:'diag', diag:{tag: posted ? 'drop-sent' : 'drop-nosupport', n:files.length}});
    if(!posted){
      toast('这个 WebView2 版本不支持取拖入路径，请用按钮选择', 'bad');
    }
  });

  window.addEventListener('resize', function(){ if(xfer){ drawChart(histSpeed[xferKind]); } });
}

// ============ 启动 ============
function boot(){
  bind();
  renderFiles();
  poll();
  setInterval(poll, 700);
  setInterval(function(){
    if($('sheet-hist').classList.contains('on')){ loadHistory(); }
  }, 4000);

  // 自动化/截图钩子：?page=recv|hist|set 直接拉开对应侧栏。
  try {
    var qp = new URLSearchParams(location.search).get('page');
    if(qp && $('sheet-' + qp)){
      setTimeout(function(){ openSheet(qp); }, 250);
    }
  } catch(e){}
}
if(document.readyState === 'loading'){
  document.addEventListener('DOMContentLoaded', boot);
} else {
  boot();
}
})();
</script>
</body>
</html>
`
