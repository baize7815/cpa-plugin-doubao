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
button{background:#1a2335;color:var(--text);border:1px solid var(--line);border-radius:9px;padding:8px 14px;cursor:pointer;font:inherit}
button:hover{border-color:var(--accent)}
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
@media(max-width:720px){.grid{grid-template-columns:1fr}}
details summary{cursor:pointer;color:var(--muted);font-size:13px}
.toast{position:fixed;right:18px;bottom:18px;background:#1a2335;border:1px solid var(--line);border-radius:10px;padding:10px 14px;max-width:360px;display:none}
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
  <details>
    <summary>添加账号（粘贴 Cookie）</summary>
    <div style="margin-top:12px">
      <div class="grid">
        <div><div class="label">账号名称</div><input id="newLabel" placeholder="例如 主号"></div>
        <div><div class="label">备注（可选）</div><input id="newNote" placeholder="可选"></div>
      </div>
      <div style="margin-top:10px"><div class="label">Cookie（浏览器完整 Cookie 字符串，等同登录态）</div><textarea id="newCookie" placeholder="从浏览器 Network 面板复制完整 Cookie 值"></textarea></div>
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

<div class="card">
  <details>
    <summary>当前插件配置（只读展示，修改请改 config.yaml）</summary>
    <div class="grid" style="margin-top:12px">
      <div><div class="label">签到接口</div><input id="cfgURL" readonly></div>
      <div><div class="label">方法</div><input id="cfgMethod" readonly></div>
      <div><div class="label">自动签到</div><input id="cfgAuto" readonly></div>
      <div><div class="label">基准时间 / 窗口</div><input id="cfgTime" readonly></div>
    </div>
    <div style="margin-top:10px"><div class="label">请求体</div><textarea id="cfgBody" readonly></textarea></div>
    <div style="margin-top:10px"><div class="label">额外请求头</div><input id="cfgHeaders" readonly></div>
    <div style="margin-top:10px"><div class="label">User-Agent</div><input id="cfgUA" readonly></div>
  </details>
</div>

<div class="card"><div class="label">状态</div><div id="status" class="muted">加载中…</div></div>
</div>
<div class="toast" id="toast"></div>
<script>
const KEY_NAMES=['cli-proxy-auth','managementKey','management_key','management-key'];
const MANUAL_KEY_NAME='doubao.managementKey';
const BASE='/v0/management/doubao/api';
const authForm=document.getElementById('auth');
const keyInput=document.getElementById('key');
const statusEl=document.getElementById('status');

function parseStoredKey(value){
  if(!value) return '';
  const raw=value.trim();
  let entry;
  try{entry=JSON.parse(raw);}catch(e){return raw.startsWith('{')||raw.startsWith('[')?'':raw;}
  if(typeof entry==='string') return entry.trim();
  if(entry&&typeof entry==='object'){
    for(const k of [entry.state?.managementKey,entry.managementKey,entry.management_key,entry.key,entry.token,entry.secret]){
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
  setTimeout(()=>{t.style.display='none';},3200);
}
async function api(path,options){
  const key=readStoredKey();
  if(!key){authForm.style.display='block';throw new Error('需要管理密钥');}
  const opt=Object.assign({headers:{Authorization:'Bearer '+key}},options||{});
  if(opt.body&&!opt.headers['Content-Type']) opt.headers['Content-Type']='application/json';
  const r=await fetch(BASE+path,opt);
  if(r.status===401){sessionStorage.removeItem(MANUAL_KEY_NAME);authForm.style.display='block';throw new Error('管理密钥无效');}
  const text=await r.text();
  let data=null;try{data=text?JSON.parse(text):null;}catch(e){}
  if(!r.ok) throw new Error((data&&data.error)||('HTTP '+r.status));
  return data;
}
function outcomeTag(row){
  if(row.done_today) return '<span class="tag ok">已签</span>';
  if(row.disabled) return '<span class="tag muted">已停用</span>';
  if(!row.has_cookie) return '<span class="tag bad">无 Cookie</span>';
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
      tb.innerHTML='<tr><td colspan="6" class="muted">还没有账号，展开下方「添加账号」粘贴 Cookie。</td></tr>';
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
    document.getElementById('cfgURL').value=c.checkin_url||'（未配置）';
    document.getElementById('cfgMethod').value=c.checkin_method||'';
    document.getElementById('cfgAuto').value=c.auto_checkin_enabled?'已开启':'已关闭';
    document.getElementById('cfgTime').value=(c.auto_checkin_time||'')+' ±'+(c.checkin_window_hours||0)+'h';
    document.getElementById('cfgBody').value=c.checkin_body||'';
    document.getElementById('cfgHeaders').value=c.extra_headers||'{}';
    document.getElementById('cfgUA').value=c.user_agent||'';
    statusEl.textContent=d.error?('错误：'+d.error):(c.checkin_url?'正常':'未配置 checkin_url，签到不会执行');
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
