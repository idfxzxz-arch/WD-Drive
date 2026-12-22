(() => {
  const state = {
    user: null,
    csrf: '',
    chunkSize: 20 * 1024 * 1024,
    parentId: null,
    movingNode: null,
    sharingFolder: null,
    activeTab: 'files',
  };

  const $ = (id) => document.getElementById(id);

  function fmtBytes(n) {
    if (!n || n <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0; let v = n;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
  }

  function fmtDate(ts) {
    if (!ts) return '-';
    return new Date(ts * 1000).toLocaleString('id-ID', {
      day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit',
    });
  }

  function isPreviewable(name) {
    const lower = (name || '').toLowerCase();
    return /\.(jpg|jpeg|png|gif|webp|pdf|mp4|webm|ogg|ogv|mov)$/.test(lower);
  }

  function showAlert(msg) {
    const el = $('app-alert');
    if (!msg) { el.classList.add('hidden'); el.textContent = ''; return; }
    el.textContent = msg;
    el.classList.remove('hidden');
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

  function showApp(me) {
    state.user = me.user;
    state.csrf = me.csrf_token;
    state.chunkSize = me.chunk_size || (20 * 1024 * 1024);
    $('user-label').textContent = `${me.user.display_name} (${me.user.role})`;
    $('quota-info').textContent = `Terpakai ${fmtBytes(me.user.used_bytes)} / ${fmtBytes(me.user.quota_bytes)}`;
    $('mount-warning').classList.toggle('hidden', !(me.disk && me.disk.mounted === false));
    $('totp-admin-warning').classList.toggle('hidden', !me.totp_setup_required);
    $('admin-tab-btn').classList.toggle('hidden', me.user.role !== 'admin');
    updateTOTPUI();
    $('login-view').classList.add('hidden');
    $('app-view').classList.remove('hidden');
    switchTab(me.totp_setup_required ? 'security' : state.activeTab);
  }

  function switchTab(tab) {
    state.activeTab = tab;
    showAlert('');
    document.querySelectorAll('.tab').forEach((b) => b.classList.toggle('active', b.dataset.tab === tab));
    ['files', 'shared', 'trash', 'security', 'admin'].forEach((t) => {
      $(`tab-${t}`).classList.toggle('hidden', t !== tab);
    });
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

  async function loadFiles(parentId) {
    state.parentId = parentId;
    showAlert('');
    const url = parentId ? `/api/files?parent_id=${encodeURIComponent(parentId)}` : '/api/files';
    try {
      const data = await api(url);
      renderBreadcrumbs(data.breadcrumbs || []);
      renderRows(data.items || []);
    } catch (e) { showAlert(e.message); }
  }

  async function doSearch(q) {
    switchTab('files');
    if (!q.trim()) { loadFiles(state.parentId); return; }
    try {
      const data = await api(`/api/files/search?q=${encodeURIComponent(q.trim())}`);
      renderBreadcrumbs([{ id: null, name: `Hasil pencarian: "${q.trim()}"` }]);
      renderRows(data.items || []);
    } catch (e) { showAlert(e.message); }
  }

  function renderBreadcrumbs(crumbs) {
    const el = $('breadcrumbs');
    el.innerHTML = '';
    const rootBtn = document.createElement('button');
    rootBtn.textContent = 'File Saya';
    rootBtn.addEventListener('click', () => loadFiles(null));
    el.appendChild(rootBtn);
    crumbs.forEach((c) => {
      const sep = document.createElement('span'); sep.textContent = '/'; el.appendChild(sep);
      const b = document.createElement('button'); b.textContent = c.name;
      if (c.id) b.addEventListener('click', () => loadFiles(c.id));
      el.appendChild(b);
    });
  }

  function openPreview(item) {
    $('preview-title').textContent = item.name;
    const body = $('preview-body');
    body.innerHTML = '';
    const url = `/api/files/${item.id}/preview`;
    const lower = item.name.toLowerCase();
    if (/\.(jpg|jpeg|png|gif|webp)$/.test(lower)) {
      const img = document.createElement('img');
      img.src = url;
      img.alt = item.name;
      body.appendChild(img);
    } else if (/\.pdf$/.test(lower)) {
      const fr = document.createElement('iframe');
      fr.src = url;
      body.appendChild(fr);
    } else if (/\.(mp4|webm|ogg|ogv|mov)$/.test(lower)) {
      const vid = document.createElement('video');
      vid.src = url;
      vid.controls = true;
      vid.preload = 'metadata';
      body.appendChild(vid);
    }
    $('preview-modal').classList.remove('hidden');
  }

  function renderRows(items) {
    const tbody = $('file-rows');
    tbody.innerHTML = '';
    $('empty-state').classList.toggle('hidden', items.length > 0);
    items.forEach((item) => {
      const tr = document.createElement('tr');
      const tdName = document.createElement('td');
      const link = document.createElement('button');
      link.className = item.is_dir ? 'node-link dir' : 'node-link';
      link.textContent = `${item.is_dir ? '📁 ' : '📄 '}${item.name}`;
      link.addEventListener('click', () => {
        if (item.is_dir) loadFiles(item.id);
        else if (isPreviewable(item.name)) openPreview(item);
        else window.location.href = `/api/files/${item.id}/download`;
      });
      tdName.appendChild(link);
      tr.appendChild(tdName);

      const tdSize = document.createElement('td');
      tdSize.className = 'col-size';
      tdSize.textContent = item.is_dir ? '-' : fmtBytes(item.size_bytes);
      tr.appendChild(tdSize);

      const tdDate = document.createElement('td');
      tdDate.className = 'col-date';
      tdDate.textContent = fmtDate(item.updated_at);
      tr.appendChild(tdDate);

      const tdAct = document.createElement('td');
      const wrap = document.createElement('div');
      wrap.className = 'actions';

      if (!item.is_dir && isPreviewable(item.name)) {
        const pv = document.createElement('button');
        pv.className = 'btn small'; pv.textContent = 'Preview';
        pv.addEventListener('click', () => openPreview(item));
        wrap.appendChild(pv);
      }

      const dl = document.createElement('a');
      dl.className = 'btn small';
      dl.href = item.is_dir ? `/api/folders/${item.id}/zip` : `/api/files/${item.id}/download`;
      dl.textContent = item.is_dir ? 'ZIP' : 'Unduh';
      wrap.appendChild(dl);

      if (item.owner_id === state.user.id) {
        if (item.is_dir) {
          const sh = document.createElement('button');
          sh.className = 'btn small'; sh.textContent = 'Bagikan';
          sh.addEventListener('click', () => openShareModal(item));
          wrap.appendChild(sh);
        }
        const rn = document.createElement('button');
        rn.className = 'btn small'; rn.textContent = 'Ubah Nama';
        rn.addEventListener('click', () => renameNode(item));
        wrap.appendChild(rn);

        const mv = document.createElement('button');
        mv.className = 'btn small'; mv.textContent = 'Pindah';
        mv.addEventListener('click', () => {
          state.movingNode = item;
          $('move-item-name').textContent = `Memindahkan: ${item.name} (ID ${item.id})`;
          $('move-target').value = item.parent_id || '';
          $('move-modal').classList.remove('hidden');
        });
        wrap.appendChild(mv);

        const del = document.createElement('button');
        del.className = 'btn small danger'; del.textContent = 'Hapus';
        del.addEventListener('click', () => deleteNode(item));
        wrap.appendChild(del);
      }
      tdAct.appendChild(wrap);
      tr.appendChild(tdAct);
      tbody.appendChild(tr);
    });
  }

  async function renameNode(item) {
    const name = prompt('Nama baru:', item.name);
    if (!name || !name.trim() || name.trim() === item.name) return;
    try {
      await api(`/api/nodes/${item.id}`, {
        method: 'PATCH', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name.trim() }),
      });
      loadFiles(state.parentId);
    } catch (e) { showAlert(e.message); }
  }

  async function deleteNode(item) {
    if (!confirm(`Hapus "${item.name}" ke tempat sampah?`)) return;
    try {
      await api(`/api/nodes/${item.id}`, { method: 'DELETE' });
      loadFiles(state.parentId);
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
        tr.innerHTML = `<td></td><td></td><td></td><td></td>`;
        const b = document.createElement('button');
        b.className = 'node-link dir'; b.textContent = `📁 ${f.name}`;
        b.addEventListener('click', () => { state.parentId = f.id; switchTab('files'); });
        tr.children[0].appendChild(b);
        tr.children[1].textContent = f.owner_name;
        tr.children[2].textContent = f.permission === 'write' ? 'Baca & Tulis' : 'Baca saja';
        const openBtn = document.createElement('button');
        openBtn.className = 'btn small'; openBtn.textContent = 'Buka';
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
      if (items.length === 0) { el.textContent = 'Belum dibagikan ke siapa pun.'; return; }
      items.forEach((s) => {
        const div = document.createElement('div');
        div.style.cssText = 'display:flex;justify-content:space-between;align-items:center;margin:4px 0';
        const span = document.createElement('span');
        span.textContent = `${s.username} — ${s.permission === 'write' ? 'Baca & Tulis' : 'Baca saja'}`;
        const rm = document.createElement('button');
        rm.className = 'btn small danger'; rm.textContent = 'Cabut';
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
        tr.innerHTML = `<td></td><td class="col-size"></td><td class="col-date"></td><td></td>`;
        tr.children[0].textContent = `${it.is_dir ? '📁 ' : '📄 '}${it.name}`;
        tr.children[1].textContent = it.is_dir ? '-' : fmtBytes(it.size_bytes);
        tr.children[2].textContent = fmtDate(it.trashed_at);
        const wrap = document.createElement('div'); wrap.className = 'actions';
        const resBtn = document.createElement('button');
        resBtn.className = 'btn small'; resBtn.textContent = 'Pulihkan';
        resBtn.addEventListener('click', async () => {
          await api(`/api/trash/${it.id}/restore`, { method: 'POST' });
          loadTrash();
        });
        const delBtn = document.createElement('button');
        delBtn.className = 'btn small danger'; delBtn.textContent = 'Hapus Permanen';
        delBtn.addEventListener('click', async () => {
          if (!confirm(`Hapus permanen "${it.name}"?`)) return;
          await api(`/api/trash/${it.id}`, { method: 'DELETE' });
          loadTrash();
        });
        wrap.appendChild(resBtn); wrap.appendChild(delBtn);
        tr.children[3].appendChild(wrap);
        tbody.appendChild(tr);
      });
    } catch (e) { showAlert(e.message); }
  }

  function updateTOTPUI() {
    if (!state.user) return;
    $('totp-status').textContent = state.user.totp_enabled
      ? 'Status 2FA: AKTIF'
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
      $('admin-stats').innerHTML = `
        <div class="stat-card"><div class="stat-label">Versi Aplikasi</div><div class="stat-value">${ov.version}</div></div>
        <div class="stat-card"><div class="stat-label">Sisa HDD</div><div class="stat-value">${d.mounted === false ? 'TIDAK TER-MOUNT' : `${fmtBytes(d.free_bytes)} / ${fmtBytes(d.total_bytes)}`}</div></div>
        <div class="stat-card"><div class="stat-label">Backup Terakhir</div><div class="stat-value">${bk.status || '-'}${bk.timestamp ? `<div class="muted" style="font-weight:400">${bk.timestamp}</div>` : ''}</div></div>
        <div class="stat-card"><div class="stat-label">Jumlah Akun</div><div class="stat-value">${ov.user_count}</div></div>
      `;

      const utbody = $('admin-user-rows');
      utbody.innerHTML = '';
      (us.users || []).forEach((u) => {
        const tr = document.createElement('tr');
        tr.innerHTML = `<td></td><td></td><td></td><td></td><td></td><td></td>`;
        tr.children[0].textContent = u.username;
        tr.children[1].textContent = u.display_name;
        tr.children[2].textContent = u.role;
        tr.children[3].textContent = `${fmtBytes(u.used_bytes)} / ${fmtBytes(u.quota_bytes)}`;
        tr.children[4].textContent = u.is_active ? 'Aktif' : 'Nonaktif';
        const wrap = document.createElement('div'); wrap.className = 'actions';
        const toggle = document.createElement('button');
        toggle.className = 'btn small'; toggle.textContent = u.is_active ? 'Nonaktifkan' : 'Aktifkan';
        toggle.addEventListener('click', async () => {
          await api(`/api/admin/users/${u.id}`, {
            method: 'PATCH', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ is_active: !u.is_active }),
          });
          loadAdmin();
        });
        const rst = document.createElement('button');
        rst.className = 'btn small'; rst.textContent = 'Reset PW';
        rst.addEventListener('click', async () => {
          const pw = prompt(`Password baru untuk ${u.username} (min 8 karakter):`);
          if (!pw) return;
          await api(`/api/admin/users/${u.id}`, {
            method: 'PATCH', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ reset_password: pw }),
          });
          alert('Password berhasil direset.');
        });
        const qt = document.createElement('button');
        qt.className = 'btn small'; qt.textContent = 'Kuota';
        qt.addEventListener('click', async () => {
          const gb = prompt(`Kuota baru (GB) untuk ${u.username}:`, Math.round(u.quota_bytes / (1024 ** 3)));
          if (!gb) return;
          await api(`/api/admin/users/${u.id}`, {
            method: 'PATCH', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ quota_gb: parseInt(gb, 10) }),
          });
          loadAdmin();
        });
        wrap.appendChild(toggle); wrap.appendChild(rst); wrap.appendChild(qt);
        tr.children[5].appendChild(wrap);
        utbody.appendChild(tr);
      });

      const ltbody = $('admin-log-rows');
      ltbody.innerHTML = '';
      (lg.items || []).forEach((l) => {
        const tr = document.createElement('tr');
        tr.innerHTML = `<td></td><td></td><td></td><td></td><td></td>`;
        tr.children[0].textContent = fmtDate(l.created_at);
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

  async function uploadFile(file) {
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

    const lsKey = uploadStorageKey(file, state.parentId);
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
          body: JSON.stringify({ parent_id: state.parentId, filename: file.name, total_size: file.size }),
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
        status.textContent = `Mengunggah bagian ${i + 1}/${totalChunks}...`;
        await api(`/api/uploads/${encodeURIComponent(session.id)}/chunks/${i}`, {
          method: 'PUT', headers: { 'Content-Type': 'application/octet-stream' }, body: file.slice(start, end),
        });
        received.add(i);
        fill.style.width = `${Math.round((received.size / totalChunks) * 100)}%`;
      }
      status.textContent = 'Menyelesaikan...';
      await api(`/api/uploads/${encodeURIComponent(session.id)}/complete`, { method: 'POST' });
      localStorage.removeItem(lsKey);
      fill.style.width = '100%'; status.textContent = 'Selesai';
      loadFiles(state.parentId);
    } catch (e) {
      status.textContent = `Gagal: ${e.message}`;
      showAlert(`Upload "${file.name}" terhenti: ${e.message}. Pilih ulang file yang sama untuk melanjutkan.`);
    }
  }

  // Event listeners
  document.querySelectorAll('.tab').forEach((b) => b.addEventListener('click', () => switchTab(b.dataset.tab)));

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

  $('search-form').addEventListener('submit', (ev) => { ev.preventDefault(); doSearch($('search-input').value); });
  $('new-folder-btn').addEventListener('click', async () => {
    const name = prompt('Nama folder baru:'); if (!name || !name.trim()) return;
    try {
      await api('/api/folders', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name.trim(), parent_id: state.parentId }),
      });
      loadFiles(state.parentId);
    } catch (e) { showAlert(e.message); }
  });
  $('refresh-btn').addEventListener('click', () => loadFiles(state.parentId));
  $('file-input').addEventListener('change', (ev) => {
    Array.from(ev.target.files || []).forEach(uploadFile); ev.target.value = '';
  });

  const dz = $('dropzone');
  ['dragenter', 'dragover'].forEach((evt) => dz.addEventListener(evt, (e) => { e.preventDefault(); dz.classList.add('dragover'); }));
  ['dragleave', 'drop'].forEach((evt) => dz.addEventListener(evt, (e) => { e.preventDefault(); dz.classList.remove('dragover'); }));
  dz.addEventListener('drop', (e) => Array.from(e.dataTransfer.files || []).forEach(uploadFile));

  $('move-cancel').addEventListener('click', () => $('move-modal').classList.add('hidden'));
  $('move-confirm').addEventListener('click', async () => {
    if (!state.movingNode) return;
    const raw = $('move-target').value.trim();
    try {
      await api(`/api/nodes/${state.movingNode.id}`, {
        method: 'PATCH', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ move: true, new_parent_id: raw === '' ? null : parseInt(raw, 10) }),
      });
      $('move-modal').classList.add('hidden'); state.movingNode = null; loadFiles(state.parentId);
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
      alert('2FA berhasil diaktifkan!');
    } catch (e) { showAlert(e.message); }
  });
  $('totp-disable-btn').addEventListener('click', async () => {
    if (!confirm('Nonaktifkan 2FA?')) return;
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
          quota_gb: parseInt($('new-u-quota').value, 10) || 20,
        }),
      });
      ev.target.reset();
      loadAdmin();
    } catch (e) { showAlert(e.message); }
  });

  bootstrap();
})();
