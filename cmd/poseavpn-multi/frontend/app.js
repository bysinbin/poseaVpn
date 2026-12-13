(function () {
  const { api, icons, esc, fmtBytes, fmtAgo, fmtUptime, toast, guard, modal, confirmBox, errText, serviceInfo, renderBanner, startPolling, copyToClipboard, openCreateTunnelModal } = window.PWG;
  const $ = (id) => document.getElementById(id);

  let state = null;
  let selected = null;           // profile name
  const busy = new Set();        // names with a connect/disconnect in progress
  let filter = '';
  let activeCategory = '__all__';
  const collapsedSections = new Set();

  $('logo').innerHTML = icons.shield;
  $('createTunnelBtn').innerHTML = icons.plus + 'Yeni Tünel';
  $('importBtn').innerHTML = icons.folder;
  $('exportAllBtn').innerHTML = icons.export;
  $('pasteBtn').innerHTML = icons.file;

  const tunnelNameOf = (t) => (t && (t.tunnel_name || t.tunnelName || ''));
  const tunnelOf = (name) => (state && state.tunnels ? state.tunnels.find((t) => tunnelNameOf(t).toLowerCase() === (name || '').toLowerCase()) : null);
  const getCategories = () => {
    if (!state || !state.profiles) return [];
    const set = new Set();
    state.profiles.forEach((p) => { if (p.category) set.add(p.category); });
    return [...set].sort((a, b) => a.localeCompare(b, 'tr'));
  };

  function chips(list, cls = '', copyable = false) {
    return list && list.length
      ? `<div class="chips">${list.map((x) => `<span class="chip mono ${cls} ${copyable ? 'copyable' : ''}" ${copyable ? `data-copy="${esc(x)}" title="Panoya kopyalamak için tıklayın"` : ''}>${esc(x)}</span>`).join('')}</div>`
      : '<span class="chip">—</span>';
  }

  // "192.168.0.0/22 → 198.18.0.0/22"  ->  { real: '192.168.1.1', virt: '198.18.1.1' } (same host offset)
  function mapExample(m) {
    const parts = String(m).split('→').map((s) => s.trim());
    if (parts.length !== 2) return null;
    const toNum = (ip) => ip.split('/')[0].split('.').reduce((a, o) => a * 256 + Number(o), 0);
    const toIp = (n) => [24, 16, 8, 0].map((s) => Math.floor(n / 2 ** s) % 256).join('.');
    const bits = Number(parts[0].split('/')[1]);
    const host = Math.min(2 ** (32 - bits) - 2, 257); // a typical address like x.x.1.1 when the range is big enough
    return { real: toIp(toNum(parts[0]) + host), virt: toIp(toNum(parts[1]) + host) };
  }

  // ------------------------------------------------------------ list
  // The UI is polled every 2s. To avoid flicker, lost scroll position and replaying
  // animations, a part of the DOM is only rebuilt when the data it shows changed.
  let listSig = '';
  let detailSig = '';
  let lastDetailSelected = null;

  let catBarSig = '';
  function renderCatBar() {
    const bar = $('catBar');
    if (!bar || !state) return;
    const cats = getCategories();
    const favCount = state.profiles.filter((p) => p.favorite).length;
    const uncatCount = state.profiles.filter((p) => !p.category).length;

    if (!cats.length && !favCount && !state.customOrder) {
      if (activeCategory !== '__all__') activeCategory = '__all__';
      bar.classList.add('hidden');
      bar.innerHTML = '';
      catBarSig = '';
      return;
    }

    if (activeCategory === '__fav__' && favCount === 0) activeCategory = '__all__';
    if (activeCategory !== '__all__' && activeCategory !== '__fav__' && activeCategory !== '__uncat__' && !cats.includes(activeCategory)) {
      activeCategory = '__all__';
    }

    const sig = JSON.stringify([activeCategory, favCount, uncatCount, !!state.customOrder, cats.map((c) => [c, state.profiles.filter((p) => p.category === c).length])]);
    if (sig === catBarSig) return;
    catBarSig = sig;

    bar.classList.remove('hidden');
    let html = `<button class="cat-pill ${activeCategory === '__all__' ? 'active' : ''}" data-cat="__all__">Tümü (${state.profiles.length})</button>`;
    if (favCount > 0) {
      html += `<button class="cat-pill fav ${activeCategory === '__fav__' ? 'active' : ''}" data-cat="__fav__">${icons.starFilled} Sabitlenenler (${favCount})</button>`;
    }
    cats.forEach((c) => {
      const cnt = state.profiles.filter((p) => p.category === c).length;
      html += `<button class="cat-pill ${activeCategory === c ? 'active' : ''}" data-cat="${esc(c)}">${esc(c)} (${cnt})</button>`;
    });
    if (cats.length > 0 && uncatCount > 0) {
      html += `<button class="cat-pill ${activeCategory === '__uncat__' ? 'active' : ''}" data-cat="__uncat__">Diğer (${uncatCount})</button>`;
    }
    if (state.customOrder) {
      html += `<button class="cat-pill reset-order" data-reset-order="1" title="Özel sıralamayı sıfırla ve A-Z sırala">↺ A-Z Sırala</button>`;
    }
    bar.innerHTML = html;
  }

  function protoBadge(proto) {
    switch ((proto || '').toLowerCase()) {
      case 'openvpn': return '<span class="tag ovpn">OVPN</span>';
      case 'l2tp': return '<span class="tag ras">L2TP</span>';
      case 'ikev2': return '<span class="tag ras">IKEv2</span>';
      case 'ipsec': return '<span class="tag ras">IPsec</span>';
      case 'tailscale': return '<span class="tag ts">TS</span>';
      default: return '<span class="tag wg">WG</span>';
    }
  }

  function renderItem(p) {
    const on = !!tunnelOf(p.name);
    const b = busy.has(p.name);
    const canDrag = !filter.trim();
    const protoTag = protoBadge(p.proto);
    return `<div class="item ${on ? 'on' : ''} ${p.name === selected ? 'sel' : ''}" data-name="${esc(p.name)}" ${canDrag ? 'draggable="true"' : ''}>
      ${canDrag ? `<span class="grip" title="Sıralamak için sürükleyin">${icons.grip}</span>` : ''}
      <div class="meta">
        <div class="nm">
          <span class="nm-text" title="${esc(p.name)}">${esc(p.name)}</span>
          ${protoTag}${p.autoConnect ? '<span class="tag auto" title="Başlangıçta otomatik bağlan">Oto</span>' : ''}${p.external ? ' <span class="tag" title="Kitaplık dışındaki dosya">dosya</span>' : ''}
        </div>
        <div class="sub-row">
          <span class="ep ${p.error ? 'err' : ''}" title="${esc(p.note || p.endpoint || '')}">${esc(p.error ? 'Geçersiz yapılandırma' : p.endpoint || '—')}</span>
          ${p.category ? `<span class="tag cat" title="Firma / Kategori: ${esc(p.category)}">${esc(p.category)}</span>` : ''}
        </div>
      </div>
      <button class="star-btn ${p.favorite ? 'on' : ''}" data-star="${esc(p.name)}" title="${p.favorite ? 'Sabitlemeyi kaldır' : 'Tepeye sabitle (Favori)'}">${p.favorite ? icons.starFilled : icons.star}</button>
      <label class="switch ${b ? 'busy' : ''}" title="${on ? 'Bağlantıyı kes' : 'Bağlan'}">
        <input type="checkbox" data-sw="${esc(p.name)}" ${on ? 'checked' : ''} ${b || p.error ? 'disabled' : ''}>
        <span></span>
      </label>
    </div>`;
  }

  function renderSection(key, icon, label, count, items, extraCls = '') {
    const collapsed = collapsedSections.has(key);
    let html = `<div class="sec-hdr ${extraCls} ${collapsed ? 'collapsed' : ''}" data-sec="${esc(key)}">
      <i class="chev">▾</i>${icon}<span>${esc(label)}</span><span class="sec-cnt">${count}</span>
    </div>`;
    if (!collapsed) {
      html += items.map(renderItem).join('');
    }
    return html;
  }

  function renderList() {
    renderCatBar();
    const q = filter.trim().toLowerCase();
    const items = state.profiles.filter((p) => {
      if (activeCategory === '__fav__' && !p.favorite) return false;
      if (activeCategory === '__uncat__' && p.category) return false;
      if (activeCategory !== '__all__' && activeCategory !== '__fav__' && activeCategory !== '__uncat__' && (p.category || '') !== activeCategory) return false;
      if (!q) return true;
      return p.name.toLowerCase().includes(q)
        || (p.endpoint || '').toLowerCase().includes(q)
        || (p.category || '').toLowerCase().includes(q)
        || (p.note || '').toLowerCase().includes(q)
        || (p.addresses || []).some((a) => a.toLowerCase().includes(q));
    });
    $('count').textContent = state.profiles.length;

    const sig = JSON.stringify([
      state.profiles.length, q, selected, activeCategory, [...collapsedSections],
      items.map((p) => [p.name, p.proto, p.endpoint, p.error, p.external, p.favorite, p.autoConnect, p.category, p.note, !!tunnelOf(p.name), busy.has(p.name)]),
    ]);
    if (sig === listSig) return;
    listSig = sig;

    const list = $('list');
    const scroll = list.scrollTop;

    if (!state.profiles.length) {
      list.innerHTML = `<div class="empty"><b>Henüz profil yok</b>.conf, .ovpn veya .zip dosyalarını içe aktararak başlayın.</div>`;
      return;
    }
    if (!items.length) { list.innerHTML = `<div class="empty">Eşleşen profil yok.</div>`; return; }

    const pinned = items.filter((p) => p.favorite);
    const rest = items.filter((p) => !p.favorite);
    const hasCategoriesInRest = rest.some((p) => !!p.category);

    let html = '';
    if (pinned.length > 0) {
      if (activeCategory === '__fav__' && rest.length === 0) {
        html += pinned.map(renderItem).join('');
      } else {
        html += renderSection('__pin__', icons.starFilled, 'Sabitlenenler', pinned.length, pinned, 'pin');
      }
    }

    if (rest.length > 0) {
      if (activeCategory === '__all__' && hasCategoriesInRest) {
        const groups = new Map();
        rest.forEach((p) => {
          const cat = p.category || '';
          if (!groups.has(cat)) groups.set(cat, []);
          groups.get(cat).push(p);
        });
        const keys = [...groups.keys()].sort((a, b) => {
          if (!a) return 1;
          if (!b) return -1;
          return a.localeCompare(b, 'tr');
        });
        keys.forEach((cat) => {
          const grp = groups.get(cat);
          html += renderSection(cat ? 'cat:' + cat : '__uncat__', cat ? icons.building : icons.folder, cat || 'Diğer', grp.length, grp);
        });
      } else {
        if (pinned.length > 0) {
          html += renderSection('__other__', icons.folder, 'Diğer Tüneller', rest.length, rest);
        } else {
          html += rest.map(renderItem).join('');
        }
      }
    }

    list.innerHTML = html;
    list.scrollTop = scroll;
  }

  // Live counters are updated in place (no rebuild), so they never flicker.
  function updateLive(t) {
    if (!t) return;
    const set = (id, v) => { const el = $(id); if (el && el.textContent !== v) el.textContent = v; };
    set('stUptime', fmtUptime(t.connected_at));
    set('stHs', fmtAgo(t.last_handshake));
    set('stRx', fmtBytes(t.rx_bytes));
    set('stTx', fmtBytes(t.tx_bytes));

    const warnEl = $('hsWarn');
    if (warnEl) {
      const now = Math.floor(Date.now() / 1000);
      const upSec = t.connected_at ? (now - t.connected_at) : 0;
      const hsAge = t.last_handshake ? (now - t.last_handshake) : 9999;
      const isWg = !t.proto || t.proto === 'wireguard';
      const stale = isWg && ((t.last_handshake === 0 && upSec >= 8) || (t.last_handshake > 0 && hsAge > 180));
      warnEl.classList.toggle('hidden', !stale);
      const msgEl = warnEl.querySelector('.msg');
      if (msgEl && stale) {
        msgEl.textContent = t.last_handshake === 0
          ? 'WireGuard el sıkışması henüz gerçekleşmedi. Sunucu adresi veya anahtarları kontrol edin.'
          : 'Son el sıkışma 3 dakikadan eski görünüyor; tünel erişimini test edebilirsiniz.';
      }
    }
  }

  // ------------------------------------------------------------ detail
  function renderDetail() {
    const body = $('detailBody');
    const p = state.profiles.find((x) => x.name === selected);
    const t = p ? tunnelOf(p.name) : null;

    const sig = JSON.stringify(p
      ? [selected, p.name, p.proto, p.error, p.endpoint, p.addresses, p.dns, p.allowedIps, p.transport, p.path, p.external,
         p.favorite, p.autoConnect, p.category, p.note, state.profiles.map((x) => x.name), activeCategory,
         !!t, t && t.addresses, t && t.dns_proxies, t && t.mappings, busy.has(p.name), state.service === 'running']
      : [null, state.tunnels.map((x) => [tunnelNameOf(x), x.addresses]), state.profiles.length]);

    if (sig === detailSig) { updateLive(t); return; }
    detailSig = sig;

    // entrance animation only when another profile was selected, not on every data change
    const fade = selected !== lastDetailSelected ? ' fade' : '';
    lastDetailSelected = selected;

    if (!p) {
      if (!state.tunnels.length) {
        body.innerHTML = `<div class="empty${fade}"><b>Bir profil seçin</b>Soldaki listeden bir profil seçin veya yeni yapılandırma içe aktarın.</div>`;
        return;
      }
      body.innerHTML = `<div class="card${fade}"><h3>Aktif tüneller</h3><div class="sum">${state.tunnels.map((x) =>
        `<div class="row"><span class="dot ok"></span><b>${esc(tunnelNameOf(x))}</b><span>${esc((x.addresses || []).join(', '))}</span></div>`).join('')}</div></div>`;
      return;
    }

    const b = busy.has(p.name);
    const sub = b ? (t ? 'Kapatılıyor…' : 'Bağlanıyor…')
      : t ? `Bağlı · ${(t.addresses || []).join(', ')}`
      : p.error ? 'Yapılandırma geçersiz' : 'Bağlı değil';

    const sibs = siblingsOf(p);
    const sibIdx = sibs.findIndex((x) => x.name === p.name);
    const canUp = sibIdx > 0;
    const canDown = sibIdx >= 0 && sibIdx < sibs.length - 1;

    body.innerHTML = `
      <div class="dhead${fade}">
        <div class="dhead-main">
          <div class="ico ${t ? 'on' : ''}">${icons.shield}</div>
          <div class="grow">
            <div class="title-row">
              <h1>${esc(p.name)}</h1>
              <button class="dhead-star ${p.favorite ? 'on' : ''}" id="favBtn" title="${p.favorite ? 'Sabitlemeyi kaldır' : 'Tepeye sabitle (Favori)'}">${p.favorite ? icons.starFilled : icons.star}</button>
              <button class="cat-chip-btn ${p.category ? '' : 'empty-cat'}" id="catMetaBtn" title="Firma / Kategori ve not düzenle">
                ${icons.building} ${p.category ? esc(p.category) : '+ Firma / Kategori'}
              </button>
              <button class="auto-btn ${p.autoConnect ? 'on' : ''}" id="autoBtn" title="Oturum açılışında otomatik bağlan ve koparsa yenile">
                ${icons.bolt} ${p.autoConnect ? 'Oto-Bağlan: Açık' : 'Oto-Bağlan'}
              </button>
              ${sibs.length > 1 ? `<span class="order-btns">
                <button class="ord-btn" id="moveUpBtn" ${canUp ? '' : 'disabled'} title="Sırada yukarı taşı (Alt+↑)">${icons.arrowUp}</button>
                <button class="ord-btn" id="moveDownBtn" ${canDown ? '' : 'disabled'} title="Sırada aşağı taşı (Alt+↓)">${icons.arrowDown}</button>
              </span>` : ''}
            </div>
            <div class="st ${t && !b ? 'on' : ''}">${esc(sub)}</div>
            ${p.note ? `<div class="profile-note">${esc(p.note)}</div>` : ''}
          </div>
        </div>
        <div class="acts">
          ${p.proto === 'wireguard' ? `<button class="btn sm" id="qrBtn" title="Mobil cihaz için WireGuard QR kodu göster">${icons.qr}QR</button>` : ''}
          <button class="btn sm" id="logBtn" title="Bağlantı günlüğünü görüntüle">${icons.file}Günlük</button>
          <button class="btn sm" id="editBtn" ${b ? 'disabled' : ''} title="${t ? 'Düzenlemek için önce bağlantıyı kesin' : 'Yapılandırmayı düzenle'}">${icons.edit}Düzenle</button>
          <button class="btn sm" id="exportBtn" ${b ? 'disabled' : ''} title="Profili dışa aktar">${icons.export}Dışa aktar</button>
          <button class="btn sm primary" id="toggleBtn" ${b || p.error || state.service !== 'running' ? 'disabled' : ''}>${icons.power}${t ? 'Bağlantıyı kes' : 'Bağlan'}</button>
          <button class="btn sm danger" id="deleteBtn" ${t || b ? 'disabled' : ''} title="${p.external ? 'Listeden kaldır (dosya silinmez)' : 'Profili sil'}">${icons.trash}</button>
        </div>
      </div>

      ${t ? `<div class="card${fade}"><h3>Canlı durum</h3><div class="stats cols3">
        <div class="stat"><div class="l">Süre</div><div class="v mono" id="stUptime"></div></div>
        <div class="stat"><div class="l">Son el sıkışma</div><div class="v" id="stHs"></div></div>
        <div class="stat"><div class="l">İndirilen</div><div class="v" id="stRx"></div></div>
        <div class="stat"><div class="l">Gönderilen</div><div class="v" id="stTx"></div></div>
      </div>
      <div class="hs-warn hidden" id="hsWarn">
        <span class="msg"></span>
        ${p.endpoint ? `<button class="btn sm" id="hsPingBtn" type="button">${icons.activity} Ping Testi</button>` : ''}
      </div>
      ${t.mappings && t.mappings.length ? `<div class="note map">
        <b>Adres eşleme</b> ${chips(t.mappings, 'accent', true)}
        <span>Bu ağ başka bir tünelle aynı adresleri kullanıyor. Bu ağdaki bir bilgisayara <b>sanal adresle</b> ulaşın.
        ${t.mappings.map(mapExample).filter(Boolean).slice(0, 2).map((e) => `Örnek: <code>${esc(e.real)}</code> yerine <code>${esc(e.virt)}</code>.`).join(' ')}</span>
      </div>` : ''}
      ${t.dns_proxies && t.dns_proxies.length ? `<div class="note">
        <b>DNS vekili</b> ${chips(t.dns_proxies, 'accent', true)}
        <span>Bu DNS adresi başka bir tünelle çakışıyor veya eşlenen bir ağda; sorgular bu tünelin arayüzüne zorlanarak gönderiliyor.</span>
      </div>` : ''}
      </div>` : ''}

      <div class="card${fade}">
        <h3>Yapılandırma</h3>
        ${p.error ? `<span class="chip" style="color:var(--bad)">${esc(p.error)}</span>` : `
        <dl class="kv">
          ${p.category ? `<dt>Firma / Kat.</dt><dd><span class="chip" style="color:#67e8f9;border-color:rgba(34,211,238,.3)">${esc(p.category)}</span></dd>` : ''}
          ${p.note ? `<dt>Not</dt><dd><span class="chip">${esc(p.note)}</span></dd>` : ''}
          <dt>Sunucu</dt><dd><div class="chips" style="align-items:center">${p.endpoint ? `<span class="chip mono accent copyable" data-copy="${esc(p.endpoint)}" title="Panoya kopyalamak için tıklayın">${esc(p.endpoint)}</span><button class="btn sm" id="pingBtn" type="button" title="Sunucu erişilebilirliğini ölç">${icons.activity} Ping</button>` : '<span class="chip">—</span>'}</div></dd>
          <dt>Adres</dt><dd>${chips(p.addresses, '', true)}</dd>
          <dt>DNS</dt><dd>${chips(p.dns, '', true)}</dd>
          <dt>Rotalar</dt><dd>${chips(p.allowedIps, '', true)}</dd>
          <dt>İletim</dt><dd>${chips([p.transport || 'udp'])}</dd>
          <dt>Kaynak</dt><dd><span class="chip mono" title="${esc(p.path)}">${p.external ? 'Dosya: ' + esc(p.path) : 'Profil kitaplığı'}</span></dd>
        </dl>`}
      </div>`;

    updateLive(t);
    const fb = $('favBtn'); if (fb) fb.onclick = () => toggleFavorite(p.name);
    const cmb = $('catMetaBtn'); if (cmb) cmb.onclick = () => editMeta(p);
    const ab = $('autoBtn'); if (ab) ab.onclick = () => toggleAutoConnect(p.name);
    const mub = $('moveUpBtn'); if (mub) mub.onclick = () => moveProfileStep(p.name, -1);
    const mdb = $('moveDownBtn'); if (mdb) mdb.onclick = () => moveProfileStep(p.name, 1);
    const qb = $('qrBtn'); if (qb) qb.onclick = () => showQR(p.name);
    const pb = $('pingBtn'); if (pb) pb.onclick = () => runPing(p.endpoint, pb);
    const hpb = $('hsPingBtn'); if (hpb) hpb.onclick = () => runPing(p.endpoint, hpb);
    const lb = $('logBtn'); if (lb) lb.onclick = () => showLog(p.name);
    const tb = $('toggleBtn'); if (tb) tb.onclick = () => toggle(p.name);
    const eb = $('editBtn'); if (eb) eb.onclick = () => editProfile(p.name);
    const xb = $('exportBtn'); if (xb) xb.onclick = () => exportProfile(p.name);
    const db = $('deleteBtn'); if (db) db.onclick = () => removeProfile(p.name);
  }

  function renderChrome() {
    const svc = serviceInfo(state.service);
    $('svcDot').className = 'dot ' + svc.cls;
    $('svcText').textContent = svc.text;
    const n = state.tunnels.length;
    $('activeDot').className = 'dot ' + (n ? 'ok' : '');
    $('activeText').textContent = n + ' aktif tünel';
    $('disconnectAll').classList.toggle('hidden', n === 0);
    $('ver').textContent = 'v' + state.version + ' · çoklu sürüm';
    renderBanner($('banner'), state, () => setTimeout(refresh, 2500));
  }

  function render() {
    if (!state) return;
    if (!selected || !state.profiles.some((p) => p.name === selected)) {
      const first = state.profiles.find((p) => tunnelOf(p.name)) || state.profiles[0];
      selected = first ? first.name : null;
    }
    renderChrome();
    renderList();
    renderDetail();
  }

  let initialInstallPromptShown = false;
  async function checkInitialInstall() {
    if (initialInstallPromptShown) return;
    if (state && state.service === 'notinstalled') {
      initialInstallPromptShown = true;
      const ok = await modal({
        title: '🛡️ PoseaVPN Servis Kurulumu',
        body: `
          <div style="line-height:1.6;font-size:13.5px;color:var(--text)">
            <p style="margin-bottom:12px">
              PoseaVPN'in güvenli VPN tünelleri açabilmesi, DNS yapılandırmasını yönetebilmesi ve
              sonrasında <b>yönetici şifresi sormadan</b> çalışabilmesi için sistem servisini kurması gerekir.
            </p>
            <div style="background:rgba(109,124,255,0.08);border:1px solid rgba(109,124,255,0.25);border-radius:8px;padding:10px 14px;color:var(--muted);font-size:12px;margin-bottom:6px">
              ℹ️ Kurulum için tek seferlik yönetici (Touch ID / parola) onayı istenecektir.
            </div>
          </div>
        `,
        actions: [
          { label: 'Şimdilik Geç', value: false },
          { label: 'Servisi Kur ve Başlat', cls: 'primary', value: true }
        ]
      });
      if (ok) {
        const res = await guard(() => api().ServiceInstall(), 'Yönetici onayı bekleniyor…');
        if (res !== undefined) {
          toast('PoseaVPN servisi başarıyla kuruldu ve başlatıldı!', 'ok');
          setTimeout(refresh, 1500);
        }
      }
    }
  }

  // ------------------------------------------------------------ actions
  async function refresh() {
    state = await api().GetState();
    checkInitialInstall();
    // do not rebuild the DOM while the user is typing in the search box
    render();
  }

  async function showLog(name) {
    let logText = 'Günlük yükleniyor…';
    try {
      logText = (await api().GetProfileLog(name)) || 'Kayıtlı günlük bulunmuyor.';
    } catch (e) {
      logText = 'Günlük alınamadı: ' + errText(e);
    }

    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div style="font-size:12.5px;color:var(--muted);margin-bottom:8px">
        <b>${esc(name)}</b> profilinin bağlantı ve motor (OpenVPN / WireGuard) günlüğü:
      </div>
      <pre class="log-view" id="logArea">${esc(logText)}</pre>
    `;

    setTimeout(() => {
      const area = wrap.querySelector('#logArea');
      if (area) area.scrollTop = area.scrollHeight;
    }, 100);

    const res = await modal({
      title: 'Bağlantı Günlüğü — ' + name,
      wide: true,
      body: wrap,
      primary: 'Kapat',
      cancel: 'Panoya Kopyala',
    });

    if (res === false) {
      try {
        await navigator.clipboard.writeText(logText);
        toast('Günlük panoya kopyalandı.', 'ok');
      } catch (_) {
        toast('Panoya kopyalanamadı.', 'warn');
      }
    }
  }

  async function promptAuthAndConnect(p) {
    let cred = { username: '', password: '' };
    try {
      cred = (await api().GetCredentials(p.name)) || cred;
    } catch (_) {}

    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div style="font-size:13px;color:var(--muted);margin-bottom:14px">
        <b>${esc(p.name)}</b> sunucusu kullanıcı adı ve şifre gerektiriyor.
      </div>
      <div class="field"><label>Kullanıcı Adı</label><input class="input" id="authU" value="${esc(cred.username || '')}" spellcheck="false" autocomplete="off" /></div>
      <div class="field" style="margin-top:12px"><label>Parola</label><input class="input" type="password" id="authP" value="${esc(cred.password || '')}" autocomplete="off" /></div>
      <label style="display:flex;align-items:center;gap:8px;margin-top:14px;font-size:12px;cursor:pointer">
        <input type="checkbox" id="authSave" ${cred.username ? 'checked' : ''} />
        <span>Giriş bilgilerini bu profil için hatırla</span>
      </label>
    `;
    const res = await modal({
      title: 'VPN Giriş Bilgileri',
      body: wrap,
      primary: 'Bağlan',
      cancel: 'İptal',
      focus: cred.username ? wrap.querySelector('#authP') : wrap.querySelector('#authU'),
    });
    if (!res) return;
    const u = wrap.querySelector('#authU').value.trim();
    const pw = wrap.querySelector('#authP').value;
    const save = wrap.querySelector('#authSave').checked;
    if (!u) {
      toast('Kullanıcı adı boş bırakılamaz.', 'bad');
      return;
    }

    busy.add(p.name);
    render();
    try {
      const msg = await api().ConnectProfileWithAuth(p.name, u, pw, save);
      if (msg) toast(msg, 'ok');
    } catch (err) {
      const errStr = String(err || '').replace('service error: ', '');
      toast(errStr, 'bad');
      // If failed, auto-offer log view
      if (errStr.includes('AUTH_FAILED') || errStr.includes('TLS')) {
        setTimeout(() => showLog(p.name), 800);
      }
    } finally {
      busy.delete(p.name);
      await refresh();
    }
  }

  async function toggle(name) {
    if (busy.has(name)) return;
    if (state.service !== 'running') { toast('Önce arka plan servisini başlatın.', 'warn'); await refresh(); return; }
    const on = !!tunnelOf(name);
    if (on) {
      busy.add(name); render();
      try {
        await guard(() => api().Disconnect(name), `'${name}' kapatıldı`);
      } finally {
        busy.delete(name);
        await refresh();
      }
      return;
    }

    const p = state.profiles.find((x) => x.name === name);
    // If profile requires auth (OpenVPN / L2TP / IKEv2) and has no saved creds, prompt directly
    if (p && p.needsAuth) {
      let cred = null;
      try { cred = await api().GetCredentials(name); } catch (_) {}
      if (!cred || !cred.username || !cred.password) {
        await promptAuthAndConnect(p);
        return;
      }
    }

    busy.add(name); render();
    try {
      const msg = await api().ConnectProfile(name);
      if (msg) toast(msg, msg.includes('warning') ? 'warn' : 'ok');
    } catch (err) {
      const errStr = String(err || '');
      if (errStr.includes('AUTH_REQUIRED')) {
        await promptAuthAndConnect(p || { name });
      } else {
        const cleanErr = errStr.replace('service error: ', '');
        toast(cleanErr, 'bad');
        if (p && (cleanErr.includes('AUTH_FAILED') || cleanErr.includes('TLS'))) {
          setTimeout(() => showLog(name), 800);
        }
      }
    } finally {
      busy.delete(name);
      await refresh();
    }
  }

  async function removeProfile(name) {
    const p = state.profiles.find((x) => x.name === name);
    const ext = p && p.external;
    const ok = await confirmBox(
      ext ? 'Listeden kaldır' : 'Profili sil',
      ext ? `'${name}' listeden kaldırılacak. Dosyanın kendisi silinmez.` : `'${name}' profili silinecek. Bu işlem geri alınamaz.`,
      ext ? 'Kaldır' : 'Sil');
    if (!ok) return;
    const r = await guard(() => api().DeleteProfile(name).then(() => true), ext ? `'${name}' listeden kaldırıldı` : `'${name}' silindi`);
    if (r) { selected = null; await refresh(); }
  }

  async function handleImportResult(res) {
    if (!res) return;
    if (res.imported.length) {
      toast(`${res.imported.length} profil içe aktarıldı` + (res.imported.length > 1 ? ': ' + res.imported.slice(0, 4).join(', ') + (res.imported.length > 4 ? '…' : '') : ''), 'ok');
      selected = res.imported[0];
    }
    res.errors.slice(0, 5).forEach((e) => toast(e, 'bad'));
    if (res.errors.length > 5) toast(`… ve ${res.errors.length - 5} hata daha`, 'bad');
    await refresh();
  }

  async function importFiles() {
    const res = await guard(() => api().ImportConfigs());
    await handleImportResult(res);
  }

  async function toggleAutoConnect(name) {
    const on = await guard(() => api().ToggleAutoConnect(name));
    if (on !== undefined) {
      toast(on ? `'${name}' başlangıçta otomatik bağlanacak` : `'${name}' otomatik bağlanma kapatıldı`, 'ok');
      await refresh();
    }
  }

  async function showQR(name) {
    const uri = await guard(() => api().GetProfileQR(name));
    if (!uri) return;
    await modal({
      title: `WireGuard QR — ${name}`,
      body: `<p style="margin-bottom:10px">Mobil WireGuard uygulamasından (iOS / Android) bu kodu okutarak tüneli saniyeler içinde aktarabilirsiniz.</p>
             <div class="qr-box"><img src="${uri}" alt="WireGuard QR" /></div>`,
      actions: [{ label: 'Kapat', cls: 'primary', value: true }],
    });
  }

  async function runPing(target, btn) {
    if (!target) return;
    if (btn) btn.disabled = true;
    try {
      const res = await guard(() => api().PingTarget(target));
      if (res) {
        toast(res.summary, res.reachable ? 'ok' : 'warn');
      }
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function toggleFavorite(name) {
    const fav = await guard(() => api().ToggleFavorite(name));
    if (fav !== undefined) {
      toast(fav ? `'${name}' tepeye sabitlendi` : `'${name}' sabitlemeden kaldırıldı`, 'ok');
      await refresh();
    }
  }

  async function editMeta(p) {
    const cats = getCategories();
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="field">
        <label>Firma / Kategori</label>
        <input class="input" id="mCat" list="mCatList" placeholder="ör. Posea Yazılım, Müşteri A, Ev…" autocomplete="off" />
        <datalist id="mCatList">${cats.map((c) => `<option value="${esc(c)}"></option>`).join('')}</datalist>
        ${cats.length ? `<div class="cat-pick" id="mCatPick">${cats.map((c) => `<button type="button" data-pick="${esc(c)}">${esc(c)}</button>`).join('')}${p.category ? `<button type="button" data-pick="" style="color:var(--muted);border-color:var(--line);background:var(--card)">Temizle</button>` : ''}</div>` : ''}
      </div>
      <div class="field" style="margin-top:12px">
        <label>Kısa Not</label>
        <input class="input" id="mNote" placeholder="ör. Canlı sunucu, mesai içi kullanım…" autocomplete="off" />
      </div>`;
    const catEl = wrap.querySelector('#mCat');
    const noteEl = wrap.querySelector('#mNote');
    catEl.value = p.category || '';
    noteEl.value = p.note || '';
    const pickBox = wrap.querySelector('#mCatPick');
    if (pickBox) {
      pickBox.addEventListener('click', (e) => {
        const b = e.target.closest('[data-pick]');
        if (b) catEl.value = b.dataset.pick;
      });
    }
    const ok = await modal({
      title: `Düzenle — ${p.name}`,
      body: wrap,
      actions: [{ label: 'Vazgeç', value: false }, { label: 'Kaydet', cls: 'primary', value: true }],
      focus: catEl,
    });
    if (!ok) return;
    const saved = await guard(() => api().SetProfileMeta(p.name, catEl.value.trim(), noteEl.value.trim()).then(() => true), 'Profil bilgileri güncellendi');
    if (saved) await refresh();
  }

  // Editor: edits the raw .conf text and the profile name, with live validation.
  async function editProfile(name) {
    let text = await guard(() => api().GetProfileText(name));
    if (text === undefined) return;
    const curProf = state && state.profiles ? state.profiles.find((x) => x.name === name) : null;
    let newName = name;
    let newCat = (curProf && curProf.category) || '';
    let newNote = (curProf && curProf.note) || '';
    const cats = getCategories();

    for (;;) {
      const wrap = document.createElement('div');
      wrap.innerHTML = `
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
          <div class="field"><label>Profil adı</label><input class="input" id="eName" spellcheck="false" /></div>
          <div class="field"><label>Firma / Kategori</label>
            <input class="input" id="eCat" list="eCatList" placeholder="ör. Müşteri A" autocomplete="off" />
            <datalist id="eCatList">${cats.map((c) => `<option value="${esc(c)}"></option>`).join('')}</datalist>
          </div>
        </div>
        <div class="field" style="margin-top:10px"><label>Kısa Not</label><input class="input" id="eNote" placeholder="ör. Uzak masaüstü bağlantısı" autocomplete="off" /></div>
        <div class="field" id="ePubField" style="margin-top:12px;display:none">
          <label style="display:flex;justify-content:space-between;align-items:center">
            <span>Açık anahtar (Public Key) — <span style="color:var(--accent2);font-weight:500">Sunucu yöneticisine verilecek</span></span>
          </label>
          <div style="display:flex;gap:8px;align-items:center;margin-top:4px">
            <input class="input mono" id="ePubKey" readonly style="flex:1;background:rgba(0,0,0,.35);cursor:text;color:var(--accent2);font-weight:600" />
            <button class="btn sm" id="eCopyPub" type="button">${icons.copy} Kopyala</button>
            <button class="btn sm" id="eRegenPub" type="button" title="Yeni bir anahtar çifti üret">${icons.refresh} Yeni Anahtar</button>
          </div>
        </div>
        <div class="field" style="margin-top:12px"><label>Yapılandırma (.conf / .ovpn)</label>
          <textarea class="textarea tall" id="eText" spellcheck="false"></textarea>
          <div class="validity" id="eValid"></div></div>`;
      const nameEl = wrap.querySelector('#eName');
      const catEl = wrap.querySelector('#eCat');
      const noteEl = wrap.querySelector('#eNote');
      const textEl = wrap.querySelector('#eText');
      const validEl = wrap.querySelector('#eValid');
      const pubField = wrap.querySelector('#ePubField');
      const pubEl = wrap.querySelector('#ePubKey');
      const copyPubBtn = wrap.querySelector('#eCopyPub');
      const regenPubBtn = wrap.querySelector('#eRegenPub');
      nameEl.value = newName;
      catEl.value = newCat;
      noteEl.value = newNote;
      textEl.value = text;

      copyPubBtn.onclick = () => copyToClipboard(pubEl.value);
      regenPubBtn.onclick = async () => {
        try {
          const newKp = await api().GenerateKeyPair();
          pubEl.value = newKp.publicKey;
          pubEl.style.color = 'var(--accent2)';
          const cur = textEl.value;
          const re = /(PrivateKey\s*=\s*)[^\r\n]+/i;
          if (re.test(cur)) {
            textEl.value = cur.replace(re, `$1${newKp.privateKey}`);
          }
          await check();
          toast('Yeni anahtar çifti oluşturuldu', 'ok');
        } catch (err) {
          toast('Anahtar üretilemedi: ' + errText(err), 'bad');
        }
      };

      let timer = null;
      const check = async () => {
        const val = textEl.value;
        const m = val.match(/PrivateKey\s*=\s*([A-Za-z0-9+/=]{40,48})/i);
        if (m && m[1]) {
          pubField.style.display = 'block';
          try {
            const derived = await api().PublicKeyFromPrivate(m[1].trim());
            if (derived) {
              pubEl.value = derived;
              pubEl.style.color = 'var(--accent2)';
            }
          } catch (e) {
            pubEl.value = '(özel anahtar geçersiz)';
            pubEl.style.color = 'var(--bad)';
          }
        } else {
          pubField.style.display = 'none';
        }
        const msg = await api().ValidateConfig(val);
        validEl.className = 'validity ' + (msg ? 'bad' : 'ok');
        validEl.textContent = msg ? msg : 'Yapılandırma geçerli';
      };
      textEl.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(check, 250); });
      setTimeout(check, 0);

      const ok = await modal({
        title: 'Yapılandırmayı düzenle',
        wide: true,
        sticky: true,
        body: wrap,
        actions: [{ label: 'Vazgeç', value: false }, { label: 'Kaydet', cls: 'primary', value: true }],
      });
      newName = nameEl.value;
      newCat = catEl.value.trim();
      newNote = noteEl.value.trim();
      text = textEl.value;
      if (!ok) return;

      const final = await guard(() => api().SaveProfileText(name, newName, text), 'Kaydedildi');
      if (final !== undefined) {
        if (api().SetProfileMeta) await api().SetProfileMeta(final, newCat, newNote);
        selected = final;
        await refresh();
        return;
      }
      // save failed (toast already shown): reopen with the edited text kept
    }
  }

  async function pasteConfig() {
    const cats = getCategories();
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
        <div class="field"><label>Profil adı</label><input class="input" id="pName" placeholder="ör. sirket-vpn" /></div>
        <div class="field"><label>Firma / Kategori <span style="opacity:.6">(isteğe bağlı)</span></label>
          <input class="input" id="pCat" list="pCatList" placeholder="ör. Müşteri A" autocomplete="off" />
          <datalist id="pCatList">${cats.map((c) => `<option value="${esc(c)}"></option>`).join('')}</datalist>
        </div>
      </div>
      <div class="field" style="margin-top:12px"><label>Yapılandırma (.conf içeriği)</label>
        <textarea class="textarea" id="pText" spellcheck="false" placeholder="[Interface]&#10;PrivateKey = …&#10;Address = 10.0.0.2/24&#10;&#10;[Peer]&#10;PublicKey = …&#10;Endpoint = host:51820&#10;AllowedIPs = 10.0.0.0/24"></textarea></div>`;
    const ok = await modal({ title: 'Yapılandırma yapıştır', body: wrap, actions: [{ label: 'Vazgeç', value: false }, { label: 'Kaydet', cls: 'primary', value: true }] });
    if (!ok) return;
    const name = wrap.querySelector('#pName').value.trim();
    const cat = wrap.querySelector('#pCat').value.trim();
    const text = wrap.querySelector('#pText').value;
    if (!name) { toast('Profil adı gerekli.', 'warn'); return; }
    const saved = await guard(() => api().ImportText(name, text), 'Profil kaydedildi');
    if (saved) {
      if (cat && api().SetProfileMeta) await api().SetProfileMeta(saved, cat, '');
      selected = saved;
      await refresh();
    }
  }

  function canReorderPair(a, b) {
    if (!a || !b || a.name === b.name) return false;
    if (a.favorite !== b.favorite) return false;
    if (!a.favorite && activeCategory === '__all__') {
      const hasCats = state.profiles.some((x) => !x.favorite && !!x.category);
      if (hasCats && (a.category || '') !== (b.category || '')) return false;
    }
    return true;
  }

  function siblingsOf(p) {
    if (!state || !state.profiles || !p) return [];
    return state.profiles.filter((x) => x.name === p.name || canReorderPair(p, x));
  }

  async function commitProfileOrder(newList) {
    state.profiles = newList;
    state.customOrder = true;
    listSig = '';
    detailSig = '';
    catBarSig = '';
    renderList();
    renderDetail();
    try {
      await api().SaveProfileOrder(newList.map((x) => x.name));
    } catch (e) {
      toast('Sıralama kaydedilemedi: ' + errText(e), 'bad');
    }
  }

  async function moveProfileRelative(srcName, targetName, after) {
    if (!state || !state.profiles) return;
    const src = state.profiles.find((x) => x.name === srcName);
    const dst = state.profiles.find((x) => x.name === targetName);
    if (!canReorderPair(src, dst)) return;

    const rest = state.profiles.filter((x) => x.name !== srcName);
    let idx = rest.findIndex((x) => x.name === targetName);
    if (idx < 0) return;
    if (after) idx++;
    rest.splice(idx, 0, src);
    await commitProfileOrder(rest);
  }

  async function moveProfileStep(name, delta) {
    if (!state || !state.profiles) return;
    const p = state.profiles.find((x) => x.name === name);
    if (!p) return;
    const sibs = siblingsOf(p);
    const i = sibs.findIndex((x) => x.name === name);
    const target = sibs[i + delta];
    if (!target) return;
    await moveProfileRelative(name, target.name, delta > 0);
  }

  async function resetProfileOrder() {
    const ok = await guard(() => api().SaveProfileOrder([]).then(() => true), 'Sıralama A-Z olarak sıfırlandı');
    if (ok) await refresh();
  }

  // ------------------------------------------------------------ events
  $('catBar').addEventListener('click', (e) => {
    const rst = e.target.closest('[data-reset-order]');
    if (rst) {
      resetProfileOrder();
      return;
    }
    const pill = e.target.closest('.cat-pill');
    if (!pill) return;
    activeCategory = pill.dataset.cat;
    if (state) renderList();
  });

  // Drag & drop reordering on #list
  let dragName = null;
  function clearDropHints() {
    $('list').querySelectorAll('.drop-before, .drop-after').forEach((el) => {
      el.classList.remove('drop-before', 'drop-after');
    });
  }

  $('list').addEventListener('dragstart', (e) => {
    if (filter.trim()) { e.preventDefault(); return; }
    if (e.target.closest('.switch, [data-star]')) { e.preventDefault(); return; }
    const it = e.target.closest('.item');
    if (!it) { e.preventDefault(); return; }
    dragName = it.dataset.name;
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'move';
      e.dataTransfer.setData('text/plain', dragName);
    }
    requestAnimationFrame(() => it.classList.add('dragging'));
  });

  $('list').addEventListener('dragover', (e) => {
    if (!dragName || !state) return;
    const over = e.target.closest('.item');
    clearDropHints();
    if (!over) return;
    const src = state.profiles.find((x) => x.name === dragName);
    const dst = state.profiles.find((x) => x.name === over.dataset.name);
    if (!canReorderPair(src, dst)) return;

    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
    const rect = over.getBoundingClientRect();
    const after = e.clientY > rect.top + rect.height / 2;
    over.classList.add(after ? 'drop-after' : 'drop-before');
  });

  $('list').addEventListener('dragleave', (e) => {
    const it = e.target.closest('.item');
    if (it && !it.contains(e.relatedTarget)) {
      it.classList.remove('drop-before', 'drop-after');
    }
  });

  $('list').addEventListener('drop', async (e) => {
    if (!dragName) return;
    const over = e.target.closest('.item');
    const srcName = dragName;
    dragName = null;
    clearDropHints();
    $('list').querySelectorAll('.dragging').forEach((el) => el.classList.remove('dragging'));
    if (!over) return;
    const rect = over.getBoundingClientRect();
    const after = e.clientY > rect.top + rect.height / 2;
    e.preventDefault();
    await moveProfileRelative(srcName, over.dataset.name, after);
  });

  $('list').addEventListener('dragend', () => {
    dragName = null;
    clearDropHints();
    $('list').querySelectorAll('.dragging').forEach((el) => el.classList.remove('dragging'));
  });

  document.addEventListener('keydown', (e) => {
    if (e.altKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown') && selected) {
      const tag = (document.activeElement && document.activeElement.tagName) || '';
      if (tag === 'INPUT' || tag === 'TEXTAREA') return;
      e.preventDefault();
      moveProfileStep(selected, e.key === 'ArrowUp' ? -1 : 1);
    }
  });

  $('detailBody').addEventListener('click', (e) => {
    const chip = e.target.closest('.chip.copyable');
    if (chip && chip.dataset.copy) {
      copyToClipboard(chip.dataset.copy, 'Kopyalandı: ' + chip.dataset.copy);
    }
  });

  $('list').addEventListener('click', (e) => {
    const secHdr = e.target.closest('.sec-hdr');
    if (secHdr) {
      const k = secHdr.dataset.sec;
      if (collapsedSections.has(k)) collapsedSections.delete(k); else collapsedSections.add(k);
      renderList();
      return;
    }
    const starBtn = e.target.closest('[data-star]');
    if (starBtn) {
      e.preventDefault();
      e.stopPropagation();
      toggleFavorite(starBtn.dataset.star);
      return;
    }
    const swLabel = e.target.closest('.switch');
    if (swLabel) {
      // handle the click ourselves; the checkbox must not flip before the backend answers
      e.preventDefault();
      e.stopPropagation();
      const input = swLabel.querySelector('[data-sw]');
      if (input && !input.disabled) toggle(input.dataset.sw);
      return;
    }
    const it = e.target.closest('.item');
    if (it) { selected = it.dataset.name; render(); }
  });

  async function exportProfile(name) {
    const res = await guard(() => api().ExportProfile(name));
    if (res) toast(`'${res}' olarak dışa aktarıldı`, 'ok');
  }

  async function exportAll() {
    const res = await guard(() => api().ExportAllZip());
    if (res) toast(res, 'ok');
  }

  $('search').addEventListener('input', (e) => { filter = e.target.value; if (state) renderList(); });
  $('createTunnelBtn').onclick = () => openCreateTunnelModal(async (created) => { if (created && created.name) selected = created.name; await refresh(); }, getCategories());
  $('importBtn').onclick = importFiles;
  $('exportAllBtn').onclick = exportAll;
  $('pasteBtn').onclick = pasteConfig;
  $('disconnectAll').onclick = async () => {
    if (!(await confirmBox('Tümünü kes', 'Tüm aktif tüneller kapatılacak.', 'Tümünü kes'))) return;
    await guard(() => api().Disconnect(''), 'Tüm tüneller kapatıldı');
    await refresh();
  };
  const rb = $('restartBtn');
  if (rb) {
    rb.onclick = async () => {
      const ok = await confirmBox('Servisi Yeniden Başlat', 'PoseaVPN arka plan servisi güncellenecek ve yeniden başlatılacak. Devam edilsin mi?', 'Yeniden Başlat');
      if (!ok) return;
      toast('Yönetici onayı (UAC) bekleniyor… Lütfen ekrandaki Evet butonuna basın.', 'warn');
      const res = await guard(() => api().ServiceRestart(), 'Yönetici onayı bekleniyor…');
      if (res !== undefined) setTimeout(refresh, 2500);
    };
  }
  $('uninstallBtn').onclick = async () => {
    if (!(await confirmBox('Servisi kaldır', 'Arka plan servisi durdurulup sistemden kaldırılacak. Devam edilsin mi?', 'Kaldır'))) return;
    const ok = await guard(() => api().ServiceUninstall(), 'Yönetici onayı bekleniyor…');
    if (ok !== undefined) setTimeout(refresh, 2500);
  };

  if (window.runtime && window.runtime.EventsOn) {
    window.runtime.EventsOn('files:dropped', async (paths) => {
      if (Array.isArray(paths) && paths.length) {
        const res = await guard(() => api().ImportFilePaths(paths));
        await handleImportResult(res);
      }
    });
  }

  setInterval(() => {
    if (!state || !selected) return;
    updateLive(tunnelOf(selected));
  }, 1000);

  startPolling(refresh, 2000);
})();
