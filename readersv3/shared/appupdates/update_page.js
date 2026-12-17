(() => {
 const $ = id => document.getElementById(id);
 const query = new URLSearchParams(location.search);
 const token = query.get('token');
 const suffix = token ? '?token=' + encodeURIComponent(token) : '';
 for (const id of ['back','help','update-link']) $(id).href += suffix;
 let snapshot = {}, submitting = false, stopped = false, disconnects = 0;
 async function request(path, options = {}) {
  const response = await fetch(path + suffix, {...options, headers:{'Content-Type':'application/json'},cache:'no-store',credentials:'same-origin'});
  if (response.status === 401) throw new Error('Autentifică-te din nou în Configurare');
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || 'Cerere nereușită');
  return data;
 }
 function render() {
  $('phase').textContent = snapshot.message || 'Se așteaptă verificarea.';
  $('versions').textContent = `Instalată: ${snapshot.current_version || '—'} · Disponibilă: ${snapshot.latest_version || '—'}`;
  $('schedule').textContent = `Fus orar: ${snapshot.timezone || 'local'}. ` + (snapshot.enabled === false ? 'Verificările automate sunt dezactivate.' : snapshot.auto_download === false ? 'Instalarea automată este dezactivată.' : 'Actualizare automată activă.');
  const date = value => value ? String(value).replace('T',' ') : '—';
  $('times').textContent = `Ultima verificare: ${date(snapshot.checked_at)} · Următoarea: ${snapshot.enabled === false ? 'dezactivată' : date(snapshot.next_check_at)}`;
  $('progress').hidden = snapshot.state !== 'downloading';
  if (snapshot.total_bytes > 0) $('progress').value = Math.max(0,Math.min(100,snapshot.percent || 0)); else $('progress').removeAttribute('value');
  $('bytes').textContent = snapshot.state === 'downloading' ? `${(Number(snapshot.received_bytes || 0)/1048576).toFixed(1)} MB${snapshot.total_bytes > 0 ? ' · '+Math.floor(snapshot.percent || 0)+'%' : ''}` : '';
  $('notes').textContent = snapshot.release_notes || '';
  $('check').disabled = !!snapshot.busy || submitting;
  $('install').disabled = !!snapshot.busy || submitting || snapshot.automatic_install === false;
 }
 async function action(value) {
  if (submitting) return;
  submitting = true; render();
  try { const result = await request('/api/app-update/action',{method:'POST',body:JSON.stringify({action:value})}); snapshot=result.status; }
  catch(error) { snapshot={...snapshot,message:error.message}; }
  finally { submitting=false; render(); }
 }
 $('check').onclick=()=>action('check');$('install').onclick=()=>action('install');
 async function poll() {
  try {snapshot=await request('/api/app-update/status');disconnects=0;render();}
  catch(error) {$('phase').textContent=snapshot.state==='installing'?(++disconnects>20?'Aplicația a fost oprită pentru actualizare. Redeschide pagina Update din meniul aplicației.':'Aplicația repornește. Se așteaptă reconectarea…'):error.message;}
  if(!stopped)setTimeout(poll,1500);
 }
 addEventListener('pagehide',()=>{stopped=true;});poll();
})();
