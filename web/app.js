(() => {
  const state = {
    user: null,
    csrf: '',
    chunkSize: 20 * 1024 * 1024,
    parentId: null,
    viewMode: localStorage.getItem('wd_view') || 'list',
    activeTab: 'home',
    movingNode: null,
    sharingFolder: null,
    ctxItem: null,
    lastItems: [],
    lastHomeItems: [],
    sharedWorkspace: true,
  };

  const $ = (id) => document.getElementById(id);

  const ICONS = {
    folder: `<svg class="ftype-icon" viewBox="0 0 24 24"><path fill="#444746" d="M10 4H4c-1.1 0-1.99.9-1.99 2L2 18c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2h-8l-2-2z"/></svg>`,
    pdf: `<svg class="ftype-icon" viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="18" rx="3" fill="#EA4335"/><text x="12" y="15" text-anchor="middle" font-size="6.8" font-weight="700" fill="#fff">PDF</text></svg>`,
    image: `<svg class="ftype-icon" viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="18" rx="3" fill="#EA4335"/><path fill="#fff" d="M7 17l3.5-4.5 2.5 3L16 12l3 5H7z"/></svg>`,
    video: `<svg class="ftype-icon" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="16" rx="3" fill="#EA4335"/><path fill="#fff" d="M10 8.5v7l6-3.5z"/></svg>`,
    sheet: `<svg class="ftype-icon" viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="18" rx="3" fill="#188038"/><path fill="#fff" d="M7 8h10v2H7zm0 3.5h4V16H7zm5.5 0H17V16h-4.5z"/></svg>`,
    doc: `<svg class="ftype-icon" viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="18" rx="3" fill="#1A73E8"/><path fill="#fff" d="M7 8h10v1.8H7zm0 3.5h10v1.8H7zm0 3.5h6.5v1.8H7z"/></svg>`,
    zip: `<svg class="ftype-icon" viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="18" rx="3" fill="#5F6368"/><path fill="#fff" d="M11 5h2v2h-2zm0 3h2v2h-2zm0 3h2v2h-2zm0 3h2v3h-2z"/></svg>`,
    file: `<svg class="ftype-icon" viewBox="0 0 24 24"><path fill="#5F6368" d="M14 2H6c-1.1 0-1.99.9-1.99 2L4 20c0 1.1.89 2 1.99 2H18c1.1 0 2-.9 2-2V8l-6-6zm4 18H6V4h7v5h5v11z"/></svg>`,
    drive: `<svg viewBox="0 0 24 24"><path d="M20 6h-8l-2-2H4c-1.1 0-1.99.9-1.99 2L2 18c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2zm0 12H4V8h16v10z"/></svg>`,
    dots: `<svg viewBox="0 0 24 24"><path d="M12 8c1.1 0 2-.9 2-2s-.9-2-2-2-2 .9-2 2 .9 2 2 2zm0 2c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2zm0 6c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2z"/></svg>`,
  };

  function iconFor(item) {
    if (item.is_dir) return ICONS.folder;
    const n = (item.name || '').toLowerCase();
    if (/\.pdf$/.test(n)) return ICONS.pdf;
    if (/\.(jpg|jpeg|png|gif|webp|bmp)$/.test(n)) return ICONS.image;
    if (/\.(mp4|webm|ogg|ogv|mov|mkv)$/.test(n)) return ICONS.video;
    if (/\.(xls|xlsx|csv|ods)$/.test(n)) return ICONS.sheet;
    if (/\.(doc|docx|odt|txt|md|rtf)$/.test(n)) return ICONS.doc;
    if (/\.(zip|rar|7z|tar|gz)$/.test(n)) return ICONS.zip;
    return ICONS.file;
  }

  function isImage(name) {
    return /\.(jpg|jpeg|png|gif|webp)$/i.test(name || '');
  }

  function isPreviewable(name) {
    return /\.(jpg|jpeg|png|gif|webp|pdf|mp4|webm|ogg|ogv|mov)$/i.test(name || '');
  }

  function fmtBytes(n) {
    if (!n || n <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0; let v = n;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
  }

  function fmtShortDate(ts) {
    if (!ts) return '-';
    return new Date(ts * 1000).toLocaleDateString('id-ID', { day: 'numeric', month: 'short' });
  }

  function fmtDateTime(ts) {
    if (!ts) return '-';
    return new Date(ts * 1000).toLocaleString('id-ID', {
      day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit',
    });
  }

  function showAlert(msg) {
    const el = $('app-alert');
    if (!msg) { el.classList.add('hidden'); el.textContent = ''; return; }
    el.textContent = msg;
    el.classList.remove('hidden');
  }

  function showWDDialog({ title, message = '', input = false, inputType = 'text', defaultValue = '', placeholder = '', okText = 'OK', cancelText = 'Batal', showCancel = true, danger = false }) {
    return new Promise((resolve) => {
      const overlay = $('wd-dialog');
      const card = $('wd-dialog-card');
      const titleEl = $('wd-dialog-title');
      const msgEl = $('wd-dialog-message');
      const inputEl = $('wd-dialog-input');
      const cancelBtn = $('wd-dialog-cancel');
      const okBtn = $('wd-dialog-ok');
      const closeBtn = $('wd-dialog-close');

      card.classList.toggle('is-danger', Boolean(danger));
      titleEl.textContent = title || 'WD Cloud';
      msgEl.textContent = message;
      msgEl.classList.toggle('hidden', !message);
      inputEl.classList.toggle('hidden', !input);
      if (input) {
        inputEl.type = inputType;
        inputEl.value = defaultValue;
        inputEl.placeholder = placeholder;
      }
      cancelBtn.textContent = cancelText;
      cancelBtn.classList.toggle('hidden', !showCancel);
      okBtn.textContent = okText;
      overlay.classList.remove('hidden');
      setTimeout(() => (input ? inputEl.focus() : okBtn.focus()), 20);

      const cleanup = (val) => {
        overlay.classList.add('hidden');
        okBtn.removeEventListener('click', onOk);
        cancelBtn.removeEventListener('click', onCancel);
        closeBtn.removeEventListener('click', onCancel);
        inputEl.removeEventListener('keydown', onKey);
        resolve(val);
      };
      const onOk = () => cleanup(input ? inputEl.value : true);
      const onCancel = () => cleanup(input ? null : false);
      const onKey = (e) => {
        if (e.key === 'Enter') { e.preventDefault(); onOk(); }
        if (e.key === 'Escape') { e.preventDefault(); onCancel(); }
      };
      okBtn.addEventListener('click', onOk);
      cancelBtn.addEventListener('click', onCancel);
      closeBtn.addEventListener('click', onCancel);
      if (input) inputEl.addEventListener('keydown', onKey);
    });
  }

  const wdConfirm = (title, message, okText = 'Ya, lanjutkan', danger = true) =>
    showWDDialog({ title, message, okText, cancelText: 'Batal', danger });
  const wdPrompt = (title, message, defaultValue = '', placeholder = '', inputType = 'text') =>
    showWDDialog({ title, message, input: true, inputType, defaultValue, placeholder, okText: 'Simpan', cancelText: 'Batal' });
  const wdAlert = (title, message) =>
    showWDDialog({ title, message, showCancel: false, okText: 'OK' });

  function closePopovers() {
    $('new-menu').classList.add('hidden');
    $('account-popover').classList.add('hidden');
    $('ctx-menu').classList.add('hidden');
  }

  function setSidebarOpen(open) {
    $('sidebar').classList.toggle('open', open);
    $('sidebar-backdrop').classList.toggle('hidden', !open);
  }

  async function api(url, opts = {}) {
    const headers = Object.assign({}, opts.headers || {});
    if (opts.method && opts.method !== 'GET' && state.csrf) {
      headers['X-CSRF-Token'] = state.csrf;
    }
    const res = await fetch(url, Object.assign({ credentials: 'same-origin' }, opts, { headers }));
    let data = null;
    const ct = res.headers.get('Content-Type') || '';
    if (ct.includes('application/json')) data = await res.json();
    if (!res.ok) {
      if (res.status === 401 && !url.includes('/api/auth/login')) showLogin();
      const err = new Error((data && data.error) || `Permintaan gagal (${res.status})`);
      err.status = res.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  function showLogin() {
    state.user = null;
    state.csrf = '';
    $('app-view').classList.add('hidden');
    $('login-view').classList.remove('hidden');
  }

  function updateQuota(user, disk) {
    const used = user.used_bytes || 0;
    const quota = user.quota_bytes || 0;
    if (quota > 0) {
      const pct = Math.min(100, Math.round((used / quota) * 100));
      $('storage-fill').style.width = `${pct}%`;
      $('quota-info').textContent = `${fmtBytes(used)} dari ${fmtBytes(quota)} telah digunakan`;
    } else if (disk && disk.total_bytes > 0) {
      const pct = Math.min(100, Math.round((disk.used_bytes / disk.total_bytes) * 100));
      $('storage-fill').style.width = `${pct}%`;
      $('quota-info').textContent = `${fmtBytes(disk.used_bytes)} dari ${fmtBytes(disk.total_bytes)} HDD terpakai`;
    } else {
      $('storage-fill').style.width = '0%';
      $('quota-info').textContent = `${fmtBytes(used)} digunakan (penuh HDD)`;
    }
  }

  function showApp(me) {
    state.user = me.user;
    state.csrf = me.csrf_token;
    state.chunkSize = me.chunk_size || (20 * 1024 * 1024);
    state.sharedWorkspace = Boolean(me.shared_workspace);
    const initial = (me.user.display_name || me.user.username || 'U').trim().charAt(0).toUpperCase();
    $('avatar-btn').textContent = initial;
    $('popover-avatar').textContent = initial;
    $('popover-name').textContent = me.user.display_name || me.user.username;
    $('popover-role').textContent = `${me.user.username} • ${me.user.role === 'admin' ? 'Admin' : 'Staf'}`;
    updateQuota(me.user, me.disk);
    $('mount-warning').classList.toggle('hidden', !(me.disk && me.disk.mounted === false));
    $('totp-admin-warning').classList.toggle('hidden', !me.totp_setup_required);
    $('admin-tab-btn').classList.toggle('hidden', me.user.role !== 'admin');
    updateTOTPUI();
    syncViewButtons();
    $('login-view').classList.add('hidden');
    $('app-view').classList.remove('hidden');
    state.parentId = null;
    switchTab('home');
  }

  function syncViewButtons() {
    document.querySelectorAll('.vt-btn').forEach((b) => {
      b.classList.toggle('active', b.dataset.view === state.viewMode);
    });
  }

  function switchTab(tab) {
    state.activeTab = tab;
    closePopovers();
    setSidebarOpen(false);
    showAlert('');
    document.querySelectorAll('.nav-pill').forEach((b) => b.classList.toggle('active', b.dataset.tab === tab));
    ['home', 'files', 'shared', 'trash', 'security', 'admin'].forEach((t) => {
      $(`tab-${t}`).classList.toggle('hidden', t !== tab);
    });
    if (tab === 'home') loadHome();
    if (tab === 'files') loadFiles(state.parentId);
    if (tab === 'shared') loadShared();
    if (tab === 'trash') loadTrash();
    if (tab === 'admin') loadAdmin();
    if (tab === 'security') updateTOTPUI();
  }

  async function bootstrap() {
    try {
      const me = await api('/api/auth/me');
      showApp(me);
    } catch {
      showLogin();
    }
  }

  async function refreshQuota() {
    try {
      const me = await api('/api/auth/me');
      state.user = me.user;
      updateQuota(me.user, me.disk);
    } catch {}
  }

  async function loadHome() {
    showAlert('');
    try {
      const [rootData, sharedData] = await Promise.all([
        api('/api/files'),
        api('/api/shared'),
      ]);
      const items = rootData.items || [];
      const shared = sharedData.items || [];
      state.lastHomeItems = items;

      // Suggested folder chips (own root folders + shared folders, up to 6)
      const chipsWrap = $('home-folders');
      chipsWrap.innerHTML = '';
      const suggested = [
        ...items.filter((x) => x.is_dir).map((f) => ({ id: f.id, name: f.name, sub: 'di Drive Saya', is_dir: true, owner_id: f.owner_id, parent_id: null })),
        ...shared.map((f) => ({ id: f.id, name: f.name, sub: 'di Dibagikan', is_dir: true, owner_id: f.owner_id, parent_id: null })),
      ].slice(0, 6);

      if (suggested.length === 0) {
        chipsWrap.innerHTML = `<div class="muted">Belum ada folder.</div>`;
      } else {
        suggested.forEach((f) => {
          const chip = document.createElement('div');
          chip.className = 'folder-chip';
          chip.innerHTML = `${ICONS.folder}<div class="folder-chip-meta"><div class="folder-chip-name"></div><div class="folder-chip-sub"></div></div>`;
          chip.querySelector('.folder-chip-name').textContent = f.name;
          chip.querySelector('.folder-chip-sub').textContent = f.sub;
          const menuBtn = document.createElement('button');
          menuBtn.className = 'icon-btn-sm';
          menuBtn.type = 'button';
          menuBtn.innerHTML = ICONS.dots;
          menuBtn.addEventListener('click', (e) => { e.stopPropagation(); openCtxMenu(e, f); });
          chip.appendChild(menuBtn);
          chip.addEventListener('click', () => { state.parentId = f.id; switchTab('files'); });
          chipsWrap.appendChild(chip);
        });
      }

      renderItemsInto($('home-items-wrap'), items, true);
      $('home-empty').classList.toggle('hidden', items.length > 0);
    } catch (e) { showAlert(e.message); }
  }

  async function loadFiles(parentId) {
    state.parentId = parentId;
    showAlert('');
    const url = parentId ? `/api/files?parent_id=${encodeURIComponent(parentId)}` : '/api/files';
    try {
      const data = await api(url);
      state.lastItems = data.items || [];
      renderBreadcrumbs(data.breadcrumbs || []);
      renderItemsInto($('files-items-wrap'), state.lastItems, false);
      $('empty-state').classList.toggle('hidden', state.lastItems.length > 0);
    } catch (e) { showAlert(e.message); }
  }

  async function doSearch(q) {
    const trimmed = q.trim();
    $('search-clear').classList.toggle('hidden', trimmed === '');
    if (!trimmed) { switchTab(state.activeTab === 'home' ? 'home' : 'files'); return; }
    switchTab('files');
    try {
      const data = await api(`/api/files/search?q=${encodeURIComponent(trimmed)}`);
      state.lastItems = data.items || [];
      renderBreadcrumbs([{ id: null, name: `Hasil: "${trimmed}"` }]);
      renderItemsInto($('files-items-wrap'), state.lastItems, false);
      $('empty-state').classList.toggle('hidden', state.lastItems.length > 0);
    } catch (e) { showAlert(e.message); }
  }

  function renderBreadcrumbs(crumbs) {
    const el = $('breadcrumbs');
    el.innerHTML = '';
    const rootBtn = document.createElement('button');
    rootBtn.textContent = 'Drive Saya';
    rootBtn.addEventListener('click', () => loadFiles(null));
    el.appendChild(rootBtn);
    crumbs.forEach((c) => {
      const sep = document.createElement('span');
      sep.className = 'crumb-sep';
      sep.textContent = '›';
      el.appendChild(sep);
      const b = document.createElement('button');
      b.textContent = c.name;
      if (c.id) b.addEventListener('click', () => loadFiles(c.id));
      el.appendChild(b);
    });
  }

  function openItem(item) {
    if (item.is_dir) {
      state.parentId = item.id;
      switchTab('files');
    } else if (isPreviewable(item.name)) {
      openPreview(item);
    } else {
      window.location.href = `/api/files/${item.id}/download`;
    }
  }

  function renderItemsInto(container, items, isHome) {
    container.innerHTML = '';
    if (!items || items.length === 0) return;

    if (state.viewMode === 'grid') {
      const grid = document.createElement('div');
      grid.className = 'drive-grid';
      items.forEach((item) => {
        const card = document.createElement('div');
        card.className = 'grid-card';
        const head = document.createElement('div');
        head.className = 'grid-card-head';
        head.innerHTML = iconFor(item);
        const name = document.createElement('div');
        name.className = 'grid-card-name';
        name.textContent = item.name;
        const dots = document.createElement('button');
        dots.className = 'icon-btn-sm';
        dots.type = 'button';
        dots.innerHTML = ICONS.dots;
        dots.addEventListener('click', (e) => { e.stopPropagation(); openCtxMenu(e, item); });
        head.appendChild(name);
        head.appendChild(dots);

        const thumb = document.createElement('div');
        thumb.className = 'grid-thumb';
        if (!item.is_dir && isImage(item.name)) {
          const img = document.createElement('img');
          img.src = `/api/files/${item.id}/preview`;
          img.alt = item.name;
          img.loading = 'lazy';
          thumb.appendChild(img);
        } else {
          thumb.innerHTML = iconFor(item);
        }
        card.appendChild(head);
        card.appendChild(thumb);
        card.addEventListener('click', () => openItem(item));
        grid.appendChild(card);
      });
      container.appendChild(grid);
      return;
    }

    // List view (exact Google Drive style)
    const table = document.createElement('table');
    table.className = 'drive-table';
    table.innerHTML = isHome
      ? `<thead><tr><th>Nama</th><th class="col-hide-sm">Alasan disarankan</th><th class="col-hide-sm">Lokasi</th><th class="col-menu"></th></tr></thead><tbody></tbody>`
      : `<thead><tr><th>Nama</th><th class="col-hide-sm">Diubah</th><th class="col-hide-sm">Ukuran</th><th class="col-menu"></th></tr></thead><tbody></tbody>`;
    const tbody = table.querySelector('tbody');

    items.forEach((item) => {
      const tr = document.createElement('tr');

      const tdName = document.createElement('td');
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `item-cell${item.is_dir ? ' is-folder' : ''}`;
      btn.innerHTML = `${iconFor(item)}<span class="item-name-text"></span>`;
      btn.querySelector('.item-name-text').textContent = item.name;
      btn.addEventListener('click', () => openItem(item));
      tdName.appendChild(btn);
      tr.appendChild(tdName);

      if (isHome) {
        const tdReason = document.createElement('td');
        tdReason.className = 'col-hide-sm muted';
        tdReason.textContent = `Diubah • ${fmtShortDate(item.updated_at)}`;
        tr.appendChild(tdReason);

        const tdLoc = document.createElement('td');
        tdLoc.className = 'col-hide-sm';
        tdLoc.innerHTML = `<span class="loc-badge">${ICONS.drive}<span>Drive Saya</span></span>`;
        tr.appendChild(tdLoc);
      } else {
        const tdDate = document.createElement('td');
        tdDate.className = 'col-hide-sm muted';
        tdDate.textContent = fmtShortDate(item.updated_at);
        tr.appendChild(tdDate);

        const tdSize = document.createElement('td');
        tdSize.className = 'col-hide-sm muted';
        tdSize.textContent = item.is_dir ? '—' : fmtBytes(item.size_bytes);
        tr.appendChild(tdSize);
      }

      const tdMenu = document.createElement('td');
      tdMenu.className = 'col-menu';
      const dots = document.createElement('button');
      dots.className = 'icon-btn-sm';
      dots.type = 'button';
      dots.innerHTML = ICONS.dots;
      dots.addEventListener('click', (e) => { e.stopPropagation(); openCtxMenu(e, item); });
      tdMenu.appendChild(dots);
      tr.appendChild(tdMenu);

      tbody.appendChild(tr);
    });
    container.appendChild(table);
  }

  function openCtxMenu(ev, item) {
    closePopovers();
    state.ctxItem = item;
    const menu = $('ctx-menu');
    menu.innerHTML = '';

    const addAction = (label, fn, isDanger = false) => {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = `menu-item${isDanger ? ' danger-text' : ''}`;
      b.textContent = label;
      b.addEventListener('click', () => { closePopovers(); fn(); });
      menu.appendChild(b);
    };

    if (!item.is_dir && isPreviewable(item.name)) {
      addAction('Preview', () => openPreview(item));
    }
    addAction(item.is_dir ? 'Unduh sebagai ZIP' : 'Unduh', () => {
      window.location.href = item.is_dir ? `/api/folders/${item.id}/zip` : `/api/files/${item.id}/download`;
    });

    if (state.sharedWorkspace || item.owner_id === state.user.id) {
      if (item.is_dir && !state.sharedWorkspace) {
        addAction('Bagikan', () => openShareModal(item));
      }
      addAction('Ubah nama', () => renameNode(item));
      addAction('Pindahkan', () => openMoveModal(item));
      const sep = document.createElement('div');
      sep.className = 'popover-sep';
      menu.appendChild(sep);
      addAction('Pindahkan ke Sampah', () => deleteNode(item), true);
    }

    menu.classList.remove('hidden');
    const rect = ev.currentTarget.getBoundingClientRect();
    const menuW = 210;
    const left = Math.max(8, Math.min(window.innerWidth - menuW - 8, rect.right - menuW));
    const top = Math.max(8, Math.min(window.innerHeight - 240, rect.bottom + 4));
    menu.style.left = `${left}px`;
    menu.style.top = `${top}px`;
  }

  function openPreview(item) {
    $('preview-title').textContent = item.name;
    $('preview-download').href = `/api/files/${item.id}/download`;
    const body = $('preview-body');
    body.innerHTML = '';
    const url = `/api/files/${item.id}/preview`;
    if (isImage(item.name)) {
      const img = document.createElement('img'); img.src = url; img.alt = item.name;
      body.appendChild(img);
    } else if (/\.pdf$/i.test(item.name)) {
      const fr = document.createElement('iframe'); fr.src = url;
      body.appendChild(fr);
    } else {
      const vid = document.createElement('video'); vid.src = url; vid.controls = true; vid.preload = 'metadata';
      body.appendChild(vid);
    }
    $('preview-modal').classList.remove('hidden');
  }

  async function renameNode(item) {
    const name = await wdPrompt('Ubah nama', `Masukkan nama baru untuk "${item.name}"`, item.name, 'Nama baru');
    if (!name || !name.trim() || name.trim() === item.name) return;
    try {
      await api(`/api/nodes/${item.id}`, {
        method: 'PATCH', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name.trim() }),
      });
      state.activeTab === 'home' ? loadHome() : loadFiles(state.parentId);
    } catch (e) { showAlert(e.message); }
  }

  async function deleteNode(item) {
    const ok = await wdConfirm('Pindahkan ke Sampah?', `"${item.name}" akan disimpan di Sampah selama 30 hari sebelum terhapus permanen.`, 'Hapus');
    if (!ok) return;
    try {
      await api(`/api/nodes/${item.id}`, { method: 'DELETE' });
      state.activeTab === 'home' ? loadHome() : loadFiles(state.parentId);
      refreshQuota();
    } catch (e) { showAlert(e.message); }
  }

  async function loadShared() {
    try {
      const data = await api('/api/shared');
      const items = data.items || [];
      const tbody = $('shared-rows');
      tbody.innerHTML = '';
      $('shared-empty').classList.toggle('hidden', items.length > 0);
      items.forEach((f) => {
        const tr = document.createElement('tr');
        tr.innerHTML = `<td></td><td class="col-hide-sm muted"></td><td class="muted"></td><td class="col-menu"></td>`;
        const b = document.createElement('button');
        b.type = 'button'; b.className = 'item-cell is-folder';
        b.innerHTML = `${ICONS.folder}<span class="item-name-text"></span>`;
        b.querySelector('.item-name-text').textContent = f.name;
        b.addEventListener('click', () => { state.parentId = f.id; switchTab('files'); });
        tr.children[0].appendChild(b);
        tr.children[1].textContent = f.owner_name;
        tr.children[2].textContent = f.permission === 'write' ? 'Editor' : 'Penglihat';
        const openBtn = document.createElement('button');
        openBtn.type = 'button'; openBtn.className = 'btn-outline small'; openBtn.textContent = 'Buka';
        openBtn.addEventListener('click', () => { state.parentId = f.id; switchTab('files'); });
        tr.children[3].appendChild(openBtn);
        tbody.appendChild(tr);
      });
    } catch (e) { showAlert(e.message); }
  }

  async function openShareModal(folder) {
    state.sharingFolder = folder;
    $('share-folder-name').textContent = `Folder: ${folder.name}`;
    $('share-modal').classList.remove('hidden');
    await refreshShareList();
  }

  async function refreshShareList() {
    if (!state.sharingFolder) return;
    try {
      const data = await api(`/api/folders/${state.sharingFolder.id}/shares`);
      const el = $('share-list');
      el.innerHTML = '';
      const items = data.items || [];
      if (items.length === 0) { el.innerHTML = `<span class="muted">Belum dibagikan ke siapa pun.</span>`; return; }
      items.forEach((s) => {
        const div = document.createElement('div');
        div.style.cssText = 'display:flex;justify-content:space-between;align-items:center;padding:6px 0;border-bottom:1px solid #E0E3E7';
        const span = document.createElement('span');
        span.textContent = `${s.username} • ${s.permission === 'write' ? 'Editor' : 'Penglihat'}`;
        const rm = document.createElement('button');
        rm.type = 'button'; rm.className = 'btn-outline small danger-text'; rm.textContent = 'Cabut';
        rm.addEventListener('click', async () => {
          await api(`/api/folders/${state.sharingFolder.id}/shares/${s.user_id}`, { method: 'DELETE' });
          refreshShareList();
        });
        div.appendChild(span); div.appendChild(rm); el.appendChild(div);
      });
    } catch (e) { showAlert(e.message); }
  }

  async function loadTrash() {
    try {
      const data = await api('/api/trash');
      const items = data.items || [];
      const tbody = $('trash-rows');
      tbody.innerHTML = '';
      $('trash-empty').classList.toggle('hidden', items.length > 0);
      items.forEach((it) => {
        const tr = document.createElement('tr');
        tr.innerHTML = `<td></td><td class="col-hide-sm muted"></td><td class="col-hide-sm muted"></td><td class="col-actions-trash"></td>`;
        const wrapName = document.createElement('div');
        wrapName.className = 'item-cell';
        wrapName.innerHTML = `${iconFor(it)}<span class="item-name-text"></span>`;
        wrapName.querySelector('.item-name-text').textContent = it.name;
        tr.children[0].appendChild(wrapName);
        tr.children[1].textContent = it.is_dir ? '—' : fmtBytes(it.size_bytes);
        tr.children[2].textContent = fmtShortDate(it.trashed_at);

        const acts = document.createElement('div');
        acts.className = 'btn-row';
        acts.style.justifyContent = 'flex-end';
        const resBtn = document.createElement('button');
        resBtn.type = 'button'; resBtn.className = 'btn-outline small'; resBtn.textContent = 'Pulihkan';
        resBtn.addEventListener('click', async () => {
          await api(`/api/trash/${it.id}/restore`, { method: 'POST' });
          loadTrash();
        });
        const delBtn = document.createElement('button');
        delBtn.type = 'button'; delBtn.className = 'btn-outline small danger-text'; delBtn.textContent = 'Hapus Permanen';
        delBtn.addEventListener('click', async () => {
          const ok = await wdConfirm('Hapus permanen?', `"${it.name}" akan dihapus selamanya dan tidak bisa dipulihkan.`, 'Hapus Permanen');
          if (!ok) return;
          await api(`/api/trash/${it.id}`, { method: 'DELETE' });
          loadTrash(); refreshQuota();
        });
        acts.appendChild(resBtn); acts.appendChild(delBtn);
        tr.children[3].appendChild(acts);
        tbody.appendChild(tr);
      });
    } catch (e) { showAlert(e.message); }
  }

  function updateTOTPUI() {
    if (!state.user) return;
    $('totp-status').textContent = state.user.totp_enabled
      ? 'Status 2FA: AKTIF — akun Anda dilindungi kode TOTP 6 digit.'
      : 'Status 2FA: NONAKTIF';
    $('totp-disable-btn').classList.toggle('hidden', !state.user.totp_enabled || state.user.role === 'admin');
  }

  async function loadAdmin() {
    try {
      const [ov, us, lg] = await Promise.all([
        api('/api/admin/overview'),
        api('/api/admin/users'),
        api('/api/admin/logs?limit=50'),
      ]);
      const d = ov.disk || {};
      const bk = ov.backup || {};
      const statsEl = $('admin-stats');
      statsEl.innerHTML = '';
      const addStat = (label, value, sub = '') => {
        const card = document.createElement('div');
        card.className = 'stat-card';
        const lbl = document.createElement('div');
        lbl.className = 'stat-label';
        lbl.textContent = label;
        const val = document.createElement('div');
        val.className = 'stat-value';
        val.textContent = value;
        if (sub) {
          const s = document.createElement('div');
          s.className = 'muted-sm';
          s.style.marginTop = '4px';
          s.textContent = sub;
          val.appendChild(s);
        }
        card.appendChild(lbl);
        card.appendChild(val);
        statsEl.appendChild(card);
      };
      addStat('Versi Aplikasi', String(ov.version || '-'));
      addStat('Sisa HDD', d.mounted === false ? 'TIDAK TER-MOUNT' : `${fmtBytes(d.free_bytes)} / ${fmtBytes(d.total_bytes)}`);
      addStat('Backup Terakhir', String(bk.status || '-'), bk.timestamp ? String(bk.timestamp) : '');
      addStat('Jumlah Akun', String(ov.user_count ?? 0));

      const utbody = $('admin-user-rows');
      utbody.innerHTML = '';
      (us.users || []).forEach((u) => {
        const tr = document.createElement('tr');
        tr.innerHTML = `<td></td><td></td><td></td><td></td><td></td><td></td>`;
        tr.children[0].textContent = u.username;
        tr.children[1].textContent = u.display_name;
        tr.children[2].textContent = u.role;
        tr.children[3].textContent = u.quota_bytes > 0
          ? `${fmtBytes(u.used_bytes)} / ${fmtBytes(u.quota_bytes)}`
          : `${fmtBytes(u.used_bytes)} / Penuh HDD`;
        tr.children[4].textContent = u.is_active ? 'Aktif' : 'Nonaktif';
        const wrap = document.createElement('div'); wrap.className = 'btn-row';
        const toggle = document.createElement('button');
        toggle.type = 'button'; toggle.className = 'btn-outline small'; toggle.textContent = u.is_active ? 'Nonaktifkan' : 'Aktifkan';
        toggle.addEventListener('click', async () => {
          await api(`/api/admin/users/${u.id}`, {
            method: 'PATCH', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ is_active: !u.is_active }),
          });
          loadAdmin();
        });
        const rst = document.createElement('button');
        rst.type = 'button'; rst.className = 'btn-outline small'; rst.textContent = 'Reset PW';
        rst.addEventListener('click', async () => {
          const pw = await wdPrompt('Reset Password', `Masukkan password baru untuk "${u.username}" (minimal 8 karakter)`, '', 'Password baru', 'password');
          if (!pw) return;
          try {
            await api(`/api/admin/users/${u.id}`, {
              method: 'PATCH', headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ reset_password: pw }),
            });
            await wdAlert('Berhasil', `Password untuk "${u.username}" telah diperbarui.`);
          } catch (e) { showAlert(e.message); }
        });
        const qt = document.createElement('button');
        qt.type = 'button'; qt.className = 'btn-outline small'; qt.textContent = 'Kuota';
        qt.addEventListener('click', async () => {
          const gb = await wdPrompt('Atur Kuota', `Masukkan kuota (GB) untuk "${u.username}". Isi 0 untuk penuh HDD.`, String(Math.round(u.quota_bytes / (1024 ** 3))), '0 = Penuh HDD', 'number');
          if (gb === null || gb === '') return;
          try {
            await api(`/api/admin/users/${u.id}`, {
              method: 'PATCH', headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ quota_gb: parseInt(gb, 10) || 0 }),
            });
            loadAdmin();
          } catch (e) { showAlert(e.message); }
        });
        wrap.appendChild(toggle); wrap.appendChild(rst); wrap.appendChild(qt);
        if (u.id !== state.user.id) {
          const del = document.createElement('button');
          del.type = 'button'; del.className = 'btn-outline small danger-text'; del.textContent = 'Hapus';
          del.addEventListener('click', async () => {
            const ok = await wdConfirm(
              `Hapus akun "${u.username}"?`,
              'Akun ini akan dihapus permanen. File milik akun ini tidak akan hilang dan otomatis dipindahkan ke akun Anda.',
              'Hapus Akun',
            );
            if (!ok) return;
            try {
              await api(`/api/admin/users/${u.id}`, { method: 'DELETE' });
              loadAdmin();
            } catch (e) { showAlert(e.message); }
          });
          wrap.appendChild(del);
        }
        tr.children[5].appendChild(wrap);
        utbody.appendChild(tr);
      });

      const ltbody = $('admin-log-rows');
      ltbody.innerHTML = '';
      (lg.items || []).forEach((l) => {
        const tr = document.createElement('tr');
        tr.innerHTML = `<td></td><td></td><td></td><td></td><td></td>`;
        tr.children[0].textContent = fmtDateTime(l.created_at);
        tr.children[1].textContent = l.username || '-';
        tr.children[2].textContent = l.action;
        tr.children[3].textContent = l.target_name || '-';
        tr.children[4].textContent = l.ip || '-';
        ltbody.appendChild(tr);
      });
    } catch (e) { showAlert(e.message); }
  }

  function uploadStorageKey(file, parentId) {
    return `kd_upload:${parentId || 'root'}:${file.name}:${file.size}:${file.lastModified}`;
  }

  async function openMoveModal(item) {
    state.movingNode = item;
    $('move-item-name').textContent = `Memindahkan: ${item.name}`;
    const sel = $('move-target');
    sel.innerHTML = `<option value="">Drive Saya (Folder Utama)</option>`;
    try {
      const data = await api('/api/folders/all');
      const folders = data.items || [];
      folders.sort((a, b) => a.path.localeCompare(b.path, 'id'));
      const excluded = new Set();
      if (item.is_dir) {
        excluded.add(item.id);
        let changed = true;
        while (changed) {
          changed = false;
          folders.forEach((f) => {
            if (f.parent_id && excluded.has(f.parent_id) && !excluded.has(f.id)) {
              excluded.add(f.id);
              changed = true;
            }
          });
        }
      }
      folders.forEach((f) => {
        if (excluded.has(f.id)) return;
        const opt = document.createElement('option');
        opt.value = String(f.id);
        opt.textContent = `📁 ${f.path}`;
        sel.appendChild(opt);
      });
    } catch {}
    sel.value = item.parent_id ? String(item.parent_id) : '';
    $('move-modal').classList.remove('hidden');
  }

  async function uploadFile(file, targetParentId = state.parentId) {
    $('upload-panel').classList.remove('hidden');
    const row = document.createElement('div'); row.className = 'upload-item';
    const head = document.createElement('div'); head.className = 'upload-item-head';
    const label = document.createElement('span'); label.textContent = `${file.name} (${fmtBytes(file.size)})`;
    const status = document.createElement('span'); status.textContent = 'Menyiapkan...';
    head.appendChild(label); head.appendChild(status);
    const bar = document.createElement('div'); bar.className = 'progress-bar';
    const fill = document.createElement('div'); fill.className = 'progress-fill';
    bar.appendChild(fill); row.appendChild(head); row.appendChild(bar);
    $('upload-list').prepend(row);

    const lsKey = uploadStorageKey(file, targetParentId);
    let session = null;
    try {
      const existingId = localStorage.getItem(lsKey);
      if (existingId) {
        try { session = await api(`/api/uploads/${encodeURIComponent(existingId)}`); }
        catch { localStorage.removeItem(lsKey); }
      }
      if (!session) {
        session = await api('/api/uploads/init', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ parent_id: targetParentId, filename: file.name, total_size: file.size }),
        });
        localStorage.setItem(lsKey, session.id);
      }
      const chunkSize = session.chunk_size || state.chunkSize;
      const totalChunks = session.total_chunks || 1;
      const received = new Set(session.received_chunks || []);
      for (let i = 0; i < totalChunks; i++) {
        if (received.has(i)) { fill.style.width = `${Math.round(((i + 1) / totalChunks) * 100)}%`; continue; }
        const start = i * chunkSize;
        const end = Math.min(start + chunkSize, file.size);
        status.textContent = `${Math.round(((i) / totalChunks) * 100)}%`;
        await api(`/api/uploads/${encodeURIComponent(session.id)}/chunks/${i}`, {
          method: 'PUT', headers: { 'Content-Type': 'application/octet-stream' }, body: file.slice(start, end),
        });
        received.add(i);
        fill.style.width = `${Math.round((received.size / totalChunks) * 100)}%`;
      }
      status.textContent = 'Menyimpan...';
      await api(`/api/uploads/${encodeURIComponent(session.id)}/complete`, { method: 'POST' });
      localStorage.removeItem(lsKey);
      fill.style.width = '100%'; status.textContent = 'Selesai';
      state.activeTab === 'home' ? loadHome() : loadFiles(state.parentId);
      refreshQuota();
    } catch (e) {
      status.textContent = 'Gagal';
      showAlert(`Upload "${file.name}" terhenti: ${e.message}. Pilih ulang file yang sama untuk melanjutkan.`);
    }
  }

  // Event wiring
  document.addEventListener('click', closePopovers);
  $('menu-toggle').addEventListener('click', (e) => { e.stopPropagation(); setSidebarOpen(!$('sidebar').classList.contains('open')); });
  $('sidebar-backdrop').addEventListener('click', () => setSidebarOpen(false));
  $('brand-home-link').addEventListener('click', (e) => { e.preventDefault(); switchTab('home'); });

  $('new-btn').addEventListener('click', (e) => {
    e.stopPropagation();
    const isHidden = $('new-menu').classList.contains('hidden');
    closePopovers();
    if (isHidden) $('new-menu').classList.remove('hidden');
  });
  $('avatar-btn').addEventListener('click', (e) => {
    e.stopPropagation();
    const isHidden = $('account-popover').classList.contains('hidden');
    closePopovers();
    if (isHidden) $('account-popover').classList.remove('hidden');
  });
  $('popover-2fa').addEventListener('click', () => switchTab('security'));
  $('security-top-btn').addEventListener('click', () => switchTab('security'));
  $('goto-2fa-btn').addEventListener('click', () => switchTab('security'));
  $('refresh-top-btn').addEventListener('click', () => switchTab(state.activeTab));

  document.querySelectorAll('.nav-pill').forEach((b) => b.addEventListener('click', () => switchTab(b.dataset.tab)));
  document.querySelectorAll('.vt-btn').forEach((b) => b.addEventListener('click', () => {
    state.viewMode = b.dataset.view;
    localStorage.setItem('wd_view', state.viewMode);
    syncViewButtons();
    if (state.activeTab === 'home') renderItemsInto($('home-items-wrap'), state.lastHomeItems, true);
    if (state.activeTab === 'files') renderItemsInto($('files-items-wrap'), state.lastItems, false);
  }));

  $('menu-new-folder').addEventListener('click', async () => {
    closePopovers();
    setSidebarOpen(false);
    const name = await wdPrompt('Folder Baru', 'Masukkan nama folder yang ingin dibuat', '', 'Contoh: Dokumen Finance');
    if (!name || !name.trim()) return;
    try {
      await api('/api/folders', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name.trim(), parent_id: state.activeTab === 'files' ? state.parentId : null }),
      });
      state.activeTab === 'home' ? loadHome() : loadFiles(state.parentId);
    } catch (e) { showAlert(e.message); }
  });

  $('file-input').addEventListener('change', (ev) => {
    closePopovers();
    setSidebarOpen(false);
    Array.from(ev.target.files || []).forEach((f) => uploadFile(f, state.activeTab === 'files' ? state.parentId : null));
    ev.target.value = '';
  });

  $('folder-input').addEventListener('change', async (ev) => {
    closePopovers();
    setSidebarOpen(false);
    const files = Array.from(ev.target.files || []);
    ev.target.value = '';
    if (files.length === 0) return;

    const baseParentId = state.activeTab === 'files' ? state.parentId : null;
    const folderCache = new Map();
    const ensureFolderPath = async (segments) => {
      let curParent = baseParentId;
      let pathKey = '';
      for (const seg of segments) {
        pathKey = pathKey ? `${pathKey}/${seg}` : seg;
        if (folderCache.has(pathKey)) {
          curParent = folderCache.get(pathKey);
          continue;
        }
        const created = await api('/api/folders', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name: seg, parent_id: curParent }),
        });
        folderCache.set(pathKey, created.id);
        curParent = created.id;
      }
      return curParent;
    };

    try {
      for (const f of files) {
        const rel = f.webkitRelativePath || f.name;
        const parts = rel.split('/').filter(Boolean);
        parts.pop(); // remove filename
        const destParentId = parts.length > 0 ? await ensureFolderPath(parts) : baseParentId;
        await uploadFile(f, destParentId);
      }
      state.activeTab === 'home' ? loadHome() : loadFiles(state.parentId);
    } catch (e) {
      showAlert(`Gagal mengunggah folder: ${e.message}`);
    }
  });
  $('upload-close-btn').addEventListener('click', () => $('upload-panel').classList.add('hidden'));

  // Drag & drop directly onto the main white panel
  const panel = $('content-panel');
  let dragDepth = 0;
  panel.addEventListener('dragenter', (e) => {
    if (!e.dataTransfer || !Array.from(e.dataTransfer.types || []).includes('Files')) return;
    e.preventDefault(); dragDepth++;
    $('drop-overlay').classList.remove('hidden');
  });
  panel.addEventListener('dragover', (e) => { e.preventDefault(); });
  panel.addEventListener('dragleave', () => {
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) $('drop-overlay').classList.add('hidden');
  });
  panel.addEventListener('drop', (e) => {
    e.preventDefault(); dragDepth = 0;
    $('drop-overlay').classList.add('hidden');
    if (e.dataTransfer && e.dataTransfer.files) {
      Array.from(e.dataTransfer.files).forEach(uploadFile);
    }
  });

  $('search-form').addEventListener('submit', (ev) => { ev.preventDefault(); doSearch($('search-input').value); });
  $('search-clear').addEventListener('click', () => { $('search-input').value = ''; $('search-clear').classList.add('hidden'); loadFiles(null); });

  $('login-form').addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const errEl = $('login-error'); errEl.classList.add('hidden');
    try {
      const data = await api('/api/auth/login', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          username: $('username').value.trim(),
          password: $('password').value,
          totp_code: $('totp-code').value.trim(),
        }),
      });
      $('password').value = ''; $('totp-code').value = ''; $('totp-field').classList.add('hidden');
      showApp(data);
    } catch (e) {
      if (e.data && e.data.totp_required) $('totp-field').classList.remove('hidden');
      errEl.textContent = e.message; errEl.classList.remove('hidden');
    }
  });

  $('logout-btn').addEventListener('click', async () => {
    try { await api('/api/auth/logout', { method: 'POST' }); } catch {}
    showLogin();
  });

  $('move-cancel').addEventListener('click', () => $('move-modal').classList.add('hidden'));
  $('move-confirm').addEventListener('click', async () => {
    if (!state.movingNode) return;
    const raw = $('move-target').value.trim();
    try {
      await api(`/api/nodes/${state.movingNode.id}`, {
        method: 'PATCH', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ move: true, new_parent_id: raw === '' ? null : parseInt(raw, 10) }),
      });
      $('move-modal').classList.add('hidden'); state.movingNode = null;
      state.activeTab === 'home' ? loadHome() : loadFiles(state.parentId);
    } catch (e) { showAlert(e.message); }
  });

  $('share-close').addEventListener('click', () => $('share-modal').classList.add('hidden'));
  $('share-save').addEventListener('click', async () => {
    if (!state.sharingFolder) return;
    try {
      await api(`/api/folders/${state.sharingFolder.id}/shares`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username: $('share-username').value.trim(), permission: $('share-perm').value }),
      });
      $('share-username').value = ''; refreshShareList();
    } catch (e) { showAlert(e.message); }
  });

  $('preview-close').addEventListener('click', () => {
    $('preview-body').innerHTML = ''; $('preview-modal').classList.add('hidden');
  });

  $('totp-setup-btn').addEventListener('click', async () => {
    try {
      const data = await api('/api/auth/2fa/setup', { method: 'POST' });
      $('totp-secret-text').textContent = data.secret;
      $('totp-enroll-box').classList.remove('hidden');
    } catch (e) { showAlert(e.message); }
  });
  $('totp-enable-btn').addEventListener('click', async () => {
    try {
      await api('/api/auth/2fa/enable', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code: $('totp-verify-code').value.trim() }),
      });
      state.user.totp_enabled = true;
      $('totp-enroll-box').classList.add('hidden');
      $('totp-admin-warning').classList.add('hidden');
      updateTOTPUI();
      await wdAlert('2FA Aktif', 'Autentikasi dua faktor (TOTP) berhasil diaktifkan.');
    } catch (e) { showAlert(e.message); }
  });
  $('totp-disable-btn').addEventListener('click', async () => {
    const ok = await wdConfirm('Nonaktifkan 2FA?', 'Akun Anda hanya akan dilindungi password tanpa kode 6 digit.', 'Nonaktifkan');
    if (!ok) return;
    try {
      await api('/api/auth/2fa/disable', { method: 'POST' });
      state.user.totp_enabled = false;
      updateTOTPUI();
    } catch (e) { showAlert(e.message); }
  });

  $('create-user-form').addEventListener('submit', async (ev) => {
    ev.preventDefault();
    try {
      await api('/api/admin/users', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          username: $('new-u-username').value.trim(),
          display_name: $('new-u-name').value.trim(),
          password: $('new-u-pass').value,
          role: $('new-u-role').value,
          quota_gb: $('new-u-quota').value === '' ? 0 : (parseInt($('new-u-quota').value, 10) || 0),
        }),
      });
      ev.target.reset();
      loadAdmin();
    } catch (e) { showAlert(e.message); }
  });

  bootstrap();
})();
