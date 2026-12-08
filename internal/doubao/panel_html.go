package doubao

// panelHTML is the static control panel. It holds no data: everything is fetched through the
// management API with the CPA management key.
const panelHTML = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>豆包签到</title>
<style>
:root{--bg:#0b0f16;--card:#121826;--line:#243047;--text:#e8eefc;--muted:#8b96ab;--accent:#4f8cff;--ok:#34d399;--warn:#fbbf24;--bad:#f87171}
*{box-sizing:border-box}
body{margin:0;background:radial-gradient(900px 400px at 20% -10%,rgba(79,140,255,.16),transparent 60%),var(--bg);color:var(--text);font:14px/1.55 "Segoe UI","Microsoft YaHei",system-ui}
.wrap{max-width:920px;margin:0 auto;padding:26px 18px 60px}
h1{font-size:20px;margin:0 0 6px}
.sub{color:var(--muted);font-size:13px;margin-bottom:18px}
.card{background:linear-gradient(180deg,#141b2b,#0f1420);border:1px solid var(--line);border-radius:14px;padding:14px 16px;margin-bottom:14px}
.label{font-size:12px;color:var(--muted);margin-bottom:6px}
.row{display:flex;gap:8px;align-items:center;flex-wrap:wrap}
input,textarea,select{background:#0d121b;border:1px solid var(--line);color:var(--text);border-radius:9px;padding:8px 10px;width:100%;font:inherit}
textarea{min-height:64px;resize:vertical;font-family:ui-monospace,Consolas,monospace;font-size:12px}
button,a.btnlink{background:#1a2335;color:var(--text);border:1px solid var(--line);border-radius:9px;padding:8px 14px;cursor:pointer;font:inherit;text-decoration:none;display:inline-block}
button:hover,a.btnlink:hover{border-color:var(--accent)}
button.primary{background:var(--accent);border-color:var(--accent);color:#fff}
button:disabled{opacity:.5;cursor:not-allowed}
table{width:100%;border-collapse:collapse;font-size:13px}
th,td{text-align:left;padding:8px 6px;border-bottom:1px solid var(--line);vertical-align:top}
th{color:var(--muted);font-weight:500;font-size:12px}
.tag{display:inline-block;padding:2px 8px;border-radius:999px;font-size:12px;border:1px solid var(--line)}
.tag.ok{color:var(--ok);border-color:rgba(52,211,153,.4)}
.tag.bad{color:var(--bad);border-color:rgba(248,113,113,.4)}
.tag.warn{color:var(--warn);border-color:rgba(251,191,36,.4)}
.tag.muted{color:var(--muted)}
.mono{font-family:ui-monospace,Consolas,monospace;font-size:12px}
.muted{color:var(--muted)}
.grid{display:grid;grid-template-columns:1fr 1fr;gap:10px}
.grid3{display:grid;grid-template-columns:1fr 1fr 1fr;gap:10px}
@media(max-width:720px){.grid,.grid3{grid-template-columns:1fr}}
details summary{cursor:pointer;color:var(--muted);font-size:13px;user-select:none}
.qrbox{margin-top:14px;padding:16px;border:1px dashed var(--line);border-radius:12px;background:#0d121b;display:none;align-items:center;gap:18px;flex-wrap:wrap}
.qrimg{width:176px;height:176px;border-radius:10px;background:#fff;padding:8px;display:block}
.toast{position:fixed;right:18px;bottom:18px;background:#1a2335;border:1px solid var(--line);border-radius:10px;padding:10px 14px;max-width:360px;display:none;z-index:20}
</style></head><body><div class="wrap">
<h1>豆包签到</h1>
<div class="sub">多账号每日「天天领额度」自动签到 · 今日 <span id="today">—</span></div>

<form id="auth" class="card" style="display:none">
  <div class="label">管理密钥</div>
  <div class="row"><input id="key" type="password" placeholder="粘贴 CPA 管理密钥" required><button type="submit" class="primary">确定</button></div>
  <p class="muted" style="font-size:12px;margin:8px 0 0">数据通过 /v0/management/doubao/api/* 读取，需要管理密钥。</p>
</form>

<div class="card">
  <div class="row" style="justify-content:space-between">
    <div><b>账号</b> <span class="muted" id="count">—</span></div>
    <div class="row">
      <button id="refresh">刷新</button>
      <button id="checkinAll" class="primary">全部签到</button>
    </div>
  </div>
  <div style="overflow-x:auto;margin-top:10px">
    <table>
      <thead><tr><th>账号</th><th>今日</th><th>最近结果</th><th>连续</th><th>计划</th><th>操作</th></tr></thead>
      <tbody id="rows"><tr><td colspan="6" class="muted">加载中…</td></tr></tbody>
    </table>
  </div>
</div>

<div class="card">
  <div class="row" style="justify-content:space-between">
    <div><b>扫码添加账号</b> <span class="tag ok" style="margin-left:6px">推荐 · 免抓 Cookie</span></div>
    <span class="muted" style="font-size:12px">支持手机「豆包 App」或「抖音 App」扫码，自动提取并保存登录态</span>
  </div>
  <div class="grid" style="margin-top:12px">
    <div><div class="label">账号名称（可选，留空自动使用豆包昵称）</div><input id="qrLabel" placeholder="留空自动读取豆包昵称"></div>
    <div><div class="label">备注（可选）</div><input id="qrNote" placeholder="可选，如 主力号 / 小号1"></div>
  </div>
  <div class="row" style="margin-top:12px">
    <button id="startQR" class="primary">获取登录二维码</button>
    <a id="openQRPage" class="btnlink" href="#" target="_blank" rel="noopener" style="display:none">在独立网页打开二维码</a>
    <span class="muted" id="qrHint" style="font-size:12px">也可在 CPA「认证文件 → OAuth 登录 → 豆包」中直接生成网页扫码链接</span>
  </div>
  <div id="qrBox" class="qrbox">
    <img id="qrImg" class="qrimg" alt="豆包扫码二维码">
    <div style="flex:1;min-width:200px">
      <div id="qrStatusTag" class="tag warn">等待扫码</div>
      <div id="qrStatusText" style="margin-top:8px;font-size:14px">请打开手机「豆包 App」或「抖音 App」扫一扫</div>
      <div class="muted" style="margin-top:6px;font-size:12px">扫码并在手机点击确认后，系统会自动保存账号并刷新上方列表，可继续扫下一个号。</div>
    </div>
  </div>
</div>

<div class="card">
  <details id="cfgDetails">
    <summary>插件全局配置（可直接在线保存，无需手动改服务器 config.yaml）</summary>
    <div style="margin-top:12px">
      <div class="grid">
        <div><div class="label">签到接口地址（checkin_url，必填）</div><input id="cfgURL" placeholder="https://www.doubao.com/..."></div>
        <div><div class="label">请求方法</div>
          <select id="cfgMethod"><option value="POST">POST</option><option value="GET">GET</option></select>
        </div>
      </div>
      <div class="grid3" style="margin-top:10px">
        <div><div class="label">每日自动签到</div>
          <select id="cfgAuto"><option value="true">开启</option><option value="false">关闭</option></select>
        </div>
        <div><div class="label">每日基准时间（HH:MM）</div><input id="cfgTimeOnly" placeholder="09:00"></div>
        <div><div class="label">随机错峰窗口（±小时）</div><input id="cfgWindow" type="number" min="1" max="12" placeholder="3"></div>
      </div>
      <div style="margin-top:10px"><div class="label">请求体（checkin_body，原样发送）</div><textarea id="cfgBody" placeholder='例如 {"activity_id":123} 或留空'></textarea></div>
      <div style="margin-top:10px"><div class="label">额外请求头（extra_headers，JSON 对象）</div><input id="cfgHeaders" placeholder='{}'></div>
      <div style="margin-top:10px"><div class="label">User-Agent（请保留 SamanthaDoubao 客户端标识）</div><input id="cfgUA"></div>
      <div class="row" style="margin-top:12px">
        <button id="saveCfg" class="primary">保存全局配置</button>
        <button id="copySniffer" type="button">复制签到接口嗅探脚本</button>
        <span class="muted" id="cfgMsg" style="font-size:12px"></span>
      </div>
      <p class="muted" style="font-size:12px;margin:8px 0 0">提示：所有账号共用同一个签到接口，只需获取一次。点击「复制签到接口嗅探脚本」，在已登录的 doubao.com 页面按 F12 → Console 粘贴回车，点一次签到即可看到接口地址与请求体。</p>
    </div>
  </details>
</div>

<div class="card">
  <details>
    <summary>手动添加账号（粘贴 Cookie · 备用方案）</summary>
    <div style="margin-top:12px">
      <div class="grid">
        <div><div class="label">账号名称</div><input id="newLabel" placeholder="例如 主号"></div>
        <div><div class="label">备注（可选）</div><input id="newNote" placeholder="可选"></div>
      </div>
      <div style="margin-top:10px"><div class="label">Cookie（浏览器完整 Cookie 字符串）</div><textarea id="newCookie" placeholder="从浏览器 Network 面板复制完整 Cookie 值"></textarea></div>
      <details style="margin-top:10px">
        <summary>该账号的独立签到配置（留空则用插件全局配置）</summary>
        <div style="margin-top:10px">
          <div class="grid">
            <div><div class="label">签到接口地址</div><input id="newURL" placeholder="留空用全局"></div>
            <div><div class="label">请求方法</div><input id="newMethod" placeholder="POST"></div>
          </div>
          <div style="margin-top:10px"><div class="label">请求体</div><textarea id="newBody" placeholder="留空用全局"></textarea></div>
          <div style="margin-top:10px"><div class="label">额外请求头（JSON）</div><input id="newHeaders" placeholder='{"x-csrf-token":"..."}'></div>
        </div>
      </details>
      <div class="row" style="margin-top:12px"><button id="addAccount" class="primary">保存账号</button><span class="muted" id="addMsg"></span></div>
    </div>
  </details>
</div>

<div class="card"><div class="label">状态</div><div id="status" class="muted">加载中…</div></div>
</div>
<div class="toast" id="toast"></div>
<script>
const KEY_NAMES=['cli-proxy-auth','cpa-auth','cpa-management-key','managementKey','management_key','management-key','secret-key','apiKey'];
const MANUAL_KEY_NAME='doubao.managementKey';
const BASE='/v0/management/doubao/api';
const authForm=document.getElementById('auth');
const keyInput=document.getElementById('key');
const statusEl=document.getElementById('status');
let qrTimer=null;

function parseStoredKey(value){
  if(!value) return '';
  const raw=value.trim();
  let entry;
  try{entry=JSON.parse(raw);}catch(e){return raw.startsWith('{')||raw.startsWith('[')?'':raw;}
  if(typeof entry==='string') return entry.trim();
  if(entry&&typeof entry==='object'){
    for(const k of [entry.state&&entry.state.managementKey,entry.managementKey,entry.management_key,entry.secretKey,entry.secret_key,entry.key,entry.token,entry.secret]){
      if(typeof k==='string'&&k.trim()) return k.trim();
    }
    return '';
  }
  return raw;
}
function readStoredKey(){
  const manual=sessionStorage.getItem(MANUAL_KEY_NAME);
  if(manual) return manual;
  for(const n of KEY_NAMES){
    const k=parseStoredKey(localStorage.getItem(n))||parseStoredKey(sessionStorage.getItem(n));
    if(k) return k;
  }
  return '';
}
function toast(msg){
  const t=document.getElementById('toast');
  t.textContent=msg;t.style.display='block';
  setTimeout(()=>{t.style.display='none';},3400);
}
async function rawManagementFetch(fullPath,options){
  const key=readStoredKey();
  if(!key){authForm.style.display='block';throw new Error('需要管理密钥');}
  const headers=Object.assign({Authorization:'Bearer '+key},(options&&options.headers)||{});
  const opt=Object.assign({},options||{},{headers});
  if(opt.body&&!opt.headers['Content-Type']) opt.headers['Content-Type']='application/json';
  const r=await fetch(fullPath,opt);
  if(r.status===401){sessionStorage.removeItem(MANUAL_KEY_NAME);authForm.style.display='block';throw new Error('管理密钥无效');}
  const text=await r.text();
  let data=null;try{data=text?JSON.parse(text):null;}catch(e){}
  if(!r.ok) throw new Error((data&&(data.error||data.message))||('HTTP '+r.status));
  return data;
}
async function api(path,options){
  return rawManagementFetch(BASE+path,options);
}
function outcomeTag(row){
  if(row.done_today) return '<span class="tag ok">已签</span>';
  if(row.disabled) return '<span class="tag muted">已停用</span>';
  if(!row.has_cookie) return '<span class="tag bad">无登录态</span>';
  return '<span class="tag warn">未签</span>';
}
function resultTag(row){
  if(!row.last_outcome) return '<span class="muted">—</span>';
  const cls={'success':'ok','already':'ok','auth_failed':'bad','risk':'warn','failed':'bad','skipped':'muted'}[row.last_outcome]||'muted';
  const amt=row.last_amount?(' +'+row.last_amount):'';
  const when=row.last_at?('<div class="muted" style="font-size:11px">'+row.last_at+'</div>'):'';
  return '<span class="tag '+cls+'">'+row.last_outcome+amt+'</span><div class="muted" style="font-size:12px;margin-top:3px">'+esc(row.last_message||'')+'</div>'+when;
}
function esc(s){return String(s==null?'':s).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));}
async function load(){
  try{
    authForm.style.display='none';
    statusEl.textContent='加载中…';
    const d=await api('/state');
    document.getElementById('today').textContent=d.today||'—';
    const rows=d.accounts||[];
    document.getElementById('count').textContent='共 '+rows.length+' 个';
    const tb=document.getElementById('rows');
    if(!rows.length){
      tb.innerHTML='<tr><td colspan="6" class="muted">还没有账号，点击下方「获取登录二维码」用手机豆包或抖音扫一扫即可添加。</td></tr>';
    }else{
      tb.innerHTML=rows.map(r=>
        '<tr><td><b>'+esc(r.label)+'</b><div class="muted mono">'+esc(r.account_id)+'</div>'+
        (r.custom_url?'<div class="tag muted" style="margin-top:3px">独立接口</div>':'')+'</td>'+
        '<td>'+outcomeTag(r)+'</td><td>'+resultTag(r)+'</td>'+
        '<td>'+(r.streak||0)+' 天</td>'+
        '<td class="muted">'+(r.planned_at||'—')+'</td>'+
        '<td><button data-id="'+esc(r.account_id)+'" class="one">签到</button></td></tr>'
      ).join('');
      tb.querySelectorAll('button.one').forEach(b=>b.addEventListener('click',()=>checkin([b.dataset.id],b)));
    }
    const c=d.config||{};
    document.getElementById('cfgURL').value=c.checkin_url||'';
    document.getElementById('cfgMethod').value=(c.checkin_method||'POST').toUpperCase();
    document.getElementById('cfgAuto').value=c.auto_checkin_enabled===false?'false':'true';
    document.getElementById('cfgTimeOnly').value=c.auto_checkin_time||'09:00';
    document.getElementById('cfgWindow').value=c.checkin_window_hours||3;
    document.getElementById('cfgBody').value=c.checkin_body||'';
    document.getElementById('cfgHeaders').value=c.extra_headers||'{}';
    document.getElementById('cfgUA').value=c.user_agent||'';
    if(!c.checkin_url){document.getElementById('cfgDetails').open=true;}
    statusEl.textContent=d.error?('错误：'+d.error):(c.checkin_url?'正常':'已就绪（请配置签到接口地址 checkin_url 后即可执行签到）');
  }catch(e){statusEl.textContent='请求失败：'+e.message;}
}
async function checkin(ids,btn){
  if(btn) btn.disabled=true;
  try{
    const d=await api('/checkin',{method:'POST',body:JSON.stringify(ids.length?{account_ids:ids}:{})});
    const rs=d.results||[];
    const ok=rs.filter(r=>r.outcome==='success'||r.outcome==='already').length;
    toast('签到完成：成功 '+ok+' / '+rs.length);
    await load();
  }catch(e){toast('签到失败：'+e.message);}
  finally{if(btn) btn.disabled=false;}
}

document.getElementById('startQR').addEventListener('click',async e=>{
  const btn=e.currentTarget;btn.disabled=true;
  if(qrTimer){clearInterval(qrTimer);qrTimer=null;}
  const tag=document.getElementById('qrStatusTag');
  const txt=document.getElementById('qrStatusText');
  const box=document.getElementById('qrBox');
  const openLink=document.getElementById('openQRPage');
  try{
    const d=await api('/qr/start',{method:'POST',body:JSON.stringify({
      label:document.getElementById('qrLabel').value.trim(),
      note:document.getElementById('qrNote').value.trim()
    })});
    document.getElementById('qrImg').src=d.qrcode;
    box.style.display='flex';
    btn.textContent='刷新二维码';
    if(d.login_url){openLink.href=d.login_url;openLink.style.display='inline-block';}
    tag.className='tag warn';tag.textContent='等待扫码';
    txt.textContent=d.message||'请打开手机「豆包 App」或「抖音 App」扫一扫';
    const st=d.state;
    qrTimer=setInterval(async()=>{
      try{
        const p=await api('/qr/poll?state='+encodeURIComponent(st));
        if(!p) return;
        txt.textContent=p.message||p.status;
        if(p.status==='scanned'){
          tag.className='tag warn';tag.textContent='已扫码 · 待确认';
        }else if(p.status==='confirmed'){
          clearInterval(qrTimer);qrTimer=null;
          tag.className='tag ok';tag.textContent='登录成功';
          document.getElementById('qrLabel').value='';
          document.getElementById('qrNote').value='';
          toast(p.message||'扫码添加账号成功');
          await load();
        }else if(p.status==='expired'||p.status==='error'){
          clearInterval(qrTimer);qrTimer=null;
          tag.className='tag bad';tag.textContent=p.status==='expired'?'二维码已过期':'扫码失败';
        }
      }catch(err){}
    },1500);
  }catch(err){
    toast('获取二维码失败：'+err.message);
  }finally{btn.disabled=false;}
});

document.getElementById('saveCfg').addEventListener('click',async e=>{
  const btn=e.currentTarget;btn.disabled=true;
  const msg=document.getElementById('cfgMsg');msg.textContent='';
  try{
    const hdrRaw=document.getElementById('cfgHeaders').value.trim()||'{}';
    try{JSON.parse(hdrRaw);}catch(err){throw new Error('额外请求头必须是合法 JSON 对象，例如 {}');}
    const payload={
      checkin_url:document.getElementById('cfgURL').value.trim(),
      checkin_method:document.getElementById('cfgMethod').value,
      auto_checkin_enabled:document.getElementById('cfgAuto').value==='true',
      auto_checkin_time:document.getElementById('cfgTimeOnly').value.trim()||'09:00',
      checkin_window_hours:parseInt(document.getElementById('cfgWindow').value||'3',10)||3,
      checkin_body:document.getElementById('cfgBody').value,
      extra_headers:hdrRaw
    };
    const ua=document.getElementById('cfgUA').value.trim();
    if(ua) payload.user_agent=ua;
    await rawManagementFetch('/v0/management/plugins/doubao/config',{method:'PATCH',body:JSON.stringify(payload)});
    msg.textContent='已保存并热生效';
    toast('全局配置已保存');
    setTimeout(load,400);
  }catch(err){msg.textContent='保存失败：'+err.message;}
  finally{btn.disabled=false;}
});

const SNIFFER_CODE="(function(){if(window.__dbCap){console.log('已在监听，请直接点签到');return;}window.__dbCap=1;var P=/checkin|check-in|sign|daily|task|reward|credit|quota|activity|claim|receive/i;var F=window.fetch;if(F)window.fetch=function(i,o){var u=typeof i==='string'?i:(i&&i.url)||'',m=(o&&o.method)||(i&&i.method)||'GET',b=(o&&o.body)||'';try{u=new URL(u,location.origin).href;}catch(e){}if(P.test(u))console.log('[豆包签到接口]',{checkin_url:u,checkin_method:String(m).toUpperCase(),checkin_body:typeof b==='string'?b:''});return F.apply(this,arguments);};var X=XMLHttpRequest.prototype,O=X.open,S=X.send;X.open=function(m,u){this._m=m;try{this._u=new URL(u,location.origin).href;}catch(e){this._u=u;}return O.apply(this,arguments);};X.send=function(b){if(P.test(this._u||''))console.log('[豆包签到接口]',{checkin_url:this._u,checkin_method:String(this._m||'GET').toUpperCase(),checkin_body:typeof b==='string'?b:''});return S.apply(this,arguments);};console.log('已开启监听，请在页面点击一次「签到」');})();";

document.getElementById('copySniffer').addEventListener('click',async()=>{
  try{
    await navigator.clipboard.writeText(SNIFFER_CODE);
    toast('嗅探脚本已复制，去 doubao.com 按 F12 粘贴到 Console 后点一次签到');
  }catch(e){
    window.prompt('复制以下脚本到 doubao.com 的 F12 Console：',SNIFFER_CODE);
  }
});

document.getElementById('refresh').addEventListener('click',load);
document.getElementById('checkinAll').addEventListener('click',e=>checkin([],e.currentTarget));
document.getElementById('addAccount').addEventListener('click',async e=>{
  const btn=e.currentTarget;btn.disabled=true;
  const msg=document.getElementById('addMsg');msg.textContent='';
  try{
    const headers=document.getElementById('newHeaders').value.trim();
    let parsed={};
    if(headers){try{parsed=JSON.parse(headers);}catch(err){throw new Error('额外请求头不是合法 JSON');}}
    await api('/accounts',{method:'POST',body:JSON.stringify({
      label:document.getElementById('newLabel').value.trim(),
      note:document.getElementById('newNote').value.trim(),
      cookie:document.getElementById('newCookie').value.trim(),
      checkin_url:document.getElementById('newURL').value.trim(),
      checkin_method:document.getElementById('newMethod').value.trim(),
      checkin_body:document.getElementById('newBody').value,
      extra_headers:parsed
    })});
    document.getElementById('newCookie').value='';
    msg.textContent='已保存';
    toast('账号已保存');
    await load();
  }catch(err){msg.textContent='失败：'+err.message;}
  finally{btn.disabled=false;}
});
authForm.addEventListener('submit',e=>{
  e.preventDefault();
  const k=keyInput.value.trim();
  if(!k) return;
  sessionStorage.setItem(MANUAL_KEY_NAME,k);
  keyInput.value='';
  load();
});
load();
</script></body></html>`
