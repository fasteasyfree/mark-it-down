// Minimal REST client for the Mark It Down API (spec §8).
// All methods reject with Error — callers must handle errors in-page (no popups).
const Api = {
  async request(path, options = {}) {
    const headers = { ...(options.json ? { 'Content-Type': 'application/json' } : {}) };
    if (window.UserSwitcher && typeof window.UserSwitcher.currentUser === 'function') {
      const user = window.UserSwitcher.currentUser();
      if (user) headers['X-Dev-User'] = user;
    }
    if (options.headers) Object.assign(headers, options.headers);
    const res = await fetch(path, { ...options, headers });
    const text = await res.text();
    let data = null;
    try { data = text ? JSON.parse(text) : null; } catch { data = { message: text }; }
    if (!res.ok) throw new Error(data?.error || data?.message || `HTTP ${res.status}`);
    return data;
  },

  listDocuments(filter = {}) {
    const qs = new URLSearchParams();
    if (filter.q) qs.set('q', filter.q);
    if (filter.tag) qs.append('tag', filter.tag);
    if (Array.isArray(filter.tags)) {
      for (const t of filter.tags) if (t) qs.append('tag', t);
    }
    if (filter.author) qs.set('author', filter.author);
    if (filter.from) qs.set('from', filter.from);
    if (filter.to) qs.set('to', filter.to);
    if (filter.deleted) qs.set('deleted', '1');
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return this.request(`/api/documents${suffix}`, { json: true });
  },
  getDocument(id) { return this.request(`/api/documents/${encodeURIComponent(id)}`, { json: true }); },
  createDocument(payload) {
    return this.request('/api/documents', {
      method: 'POST', json: true, body: JSON.stringify(payload),
    });
  },

  // Download the scratch (temp) version of a document. Returns { blob, filename }.
  async downloadTemp(id) {
    const headers = {};
    if (window.UserSwitcher && typeof window.UserSwitcher.currentUser === 'function') {
      const user = window.UserSwitcher.currentUser();
      if (user) headers['X-Dev-User'] = user;
    }
    const res = await fetch(`/api/documents/${encodeURIComponent(id)}/temp/download`, { headers });
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try { const data = await res.json(); msg = data?.error || data?.message || msg; } catch (_) {}
      throw new Error(msg);
    }
    const blob = await res.blob();
    const cd = res.headers.get('Content-Disposition') || '';
    const m = cd.match(/filename="?([^";]+)"?/);
    return { blob, filename: m ? m[1] : `temp-${encodeURIComponent(id)}.md` };
  },

  // List available markdown templates + the configured default.
  async listTemplates() {
    const res = await fetch('/api/templates');
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json();
  },

  // Export options: which download formats are available.
  async exportOptions() {
    const res = await fetch('/api/export/options');
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json();
  },

  // Download a document in the requested format. Returns a Promise that
  // resolves to { blob, filename } so the caller can save/trigger the save.
  // options.includeSupplement: include supplementary files in the zip.
  async download(id, format, options = {}) {
    const headers = {};
    if (window.UserSwitcher && typeof window.UserSwitcher.currentUser === 'function') {
      const user = window.UserSwitcher.currentUser();
      if (user) headers['X-Dev-User'] = user;
    }
    const qs = new URLSearchParams();
    qs.set('format', format);
    if (options.includeSupplement) qs.set('includeSupplement', '1');
    const res = await fetch(`/api/documents/${encodeURIComponent(id)}/download?${qs.toString()}`, { headers });
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try { const data = await res.json(); msg = data?.error || data?.message || msg; } catch (_) {}
      throw new Error(msg);
    }
    const blob = await res.blob();
    // The Content-Disposition header carries the filename.
    const cd = res.headers.get('Content-Disposition') || '';
    const m = cd.match(/filename="?([^";]+)"?/);
    const ext = format === 'html' ? 'html' : (format === 'pdf' ? 'pdf' : 'md');
    const filename = m ? m[1] : `${id}.${ext}`;
    return { blob, filename };
  },
  updateDocument(id, payload) {
    return this.request(`/api/documents/${encodeURIComponent(id)}`, {
      method: 'PUT', json: true, body: JSON.stringify(payload),
    });
  },
  // Metadata-only edits (title/tags) — no version snapshot, no comment required
  updateMeta(id, payload) {
    return this.request(`/api/documents/${encodeURIComponent(id)}`, {
      method: 'PATCH', json: true, body: JSON.stringify(payload),
    });
  },
  deleteDocument(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}`, { method: 'DELETE', json: true });
  },
  restoreDocument(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/restore`, { method: 'POST', json: true });
  },
  permanentDeleteDocument(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/permanent`, { method: 'DELETE', json: true });
  },

  // Scratch files (spec §5.2). Attribution is server-side from the
  // X-Dev-User identity header — never client-supplied.
  putTemp(id, content) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/temp`, {
      method: 'PUT', json: true, body: JSON.stringify({ content }),
    });
  },
  getTemp(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/temp`, { json: true });
  },
  purgeTemp(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/temp`, { method: 'DELETE', json: true });
  },

  // History (spec §2.4)
  history(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/history`, { json: true });
  },
  getVersion(id, ts) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/history/${encodeURIComponent(ts)}`, { json: true });
  },
  restoreVersion(id, ts, comment) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/history/${encodeURIComponent(ts)}/restore`, {
      method: 'POST', json: true, body: JSON.stringify({ comment }),
    });
  },

  forceUnlock(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/lock/force_unlock`, {
      method: 'POST', json: true, body: '{}',
    });
  },

  // Locking (spec §2.5)
  acquireLock(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/lock`, {
      method: 'POST', json: true, body: '{}',
    });
  },
  releaseLock(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/lock/unlock`, {
      method: 'POST', json: true, body: '{}',
    });
  },

  // Server-side lock configuration (TTL + confirm-prompt window)
  getLockConfig() {
    return this.request('/api/config/locks', { json: true });
  },

  // Renew the lock expiry (user still needs to edit)
  confirmLock(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/lock/confirm`, {
      method: 'POST', json: true, body: '{}',
    });
  },

  // Tag suggestions + mandatory tags (system tags live in tags.txt)
  async listTags() {
    const res = await fetch('/api/tags');
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json();
  },

  // Supplementary files (files stored in <doc>/supplementary/)
  uploadSupplementary(id, file) {
    const form = new FormData();
    form.append('file', file, file.name);
    return this.request(`/api/documents/${encodeURIComponent(id)}/supplementary`, {
      method: 'POST', body: form, // no Content-Type — browser sets boundary
    });
  },
  listSupplementary(id) {
    return this.request(`/api/documents/${encodeURIComponent(id)}/supplementary`, { json: true });
  },

  // Images (spec §5.3)
  uploadImage(id, file, description) {
    const form = new FormData();
    form.append('image', file, file.name);
    form.append('description', description);
    return this.request(`/api/documents/${encodeURIComponent(id)}/images`, {
      method: 'POST', body: form, // no Content-Type — browser sets boundary
    });
  },
};

// Management endpoints (admin only — enforced server-side).
Api.management = {
  jobs() { return Api.request('/api/management/jobs', { json: true }); },
  runJob(name) { return Api.request(`/api/management/jobs/${encodeURIComponent(name)}/run`, { method: 'POST', json: true }); },
  getConfig() { return Api.request('/api/management/config', { json: true }); },
  postConfig(payload) {
    return Api.request('/api/management/config', { method: 'POST', json: true, body: JSON.stringify(payload) });
  },
  listTemplates() { return Api.request('/api/management/templates', { json: true }); },
  getTemplate(name) { return Api.request(`/api/management/templates/${encodeURIComponent(name)}`, { json: true }); },
  saveTemplate(name, content, meta) {
    // The PUT replaces the whole sidecar: always send the three fields
    // (empty strings clear them).
    const body = { content: content, displayName: '', prefix: '', color: '' };
    if (meta) {
      if (meta.displayName != null) body.displayName = meta.displayName;
      if (meta.prefix != null) body.prefix = meta.prefix;
      if (meta.color != null) body.color = meta.color;
    }
    return Api.request(`/api/management/templates/${encodeURIComponent(name)}`, { method: 'PUT', json: true, body: JSON.stringify(body) });
  },
  createTemplate(content, meta) {
    const body = { content };
    if (meta) {
      if (meta.name) body.name = meta.name;
      if (meta.displayName) body.displayName = meta.displayName;
      if (meta.prefix) body.prefix = meta.prefix;
      if (meta.color) body.color = meta.color;
    }
    return Api.request('/api/management/templates', { method: 'POST', json: true, body: JSON.stringify(body) });
  },
  deleteTemplate(name) {
    return Api.request(`/api/management/templates/${encodeURIComponent(name)}`, { method: 'DELETE' });
  },
};
