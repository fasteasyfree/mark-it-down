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
    if (filter.status) qs.set('status', filter.status);
    if (filter.tag) qs.set('tag', filter.tag);
    if (filter.author) qs.set('author', filter.author);
    if (filter.from) qs.set('from', filter.from);
    if (filter.to) qs.set('to', filter.to);
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return this.request(`/api/documents${suffix}`, { json: true });
  },
  getDocument(id) { return this.request(`/api/documents/${id}`, { json: true }); },
  createDocument(payload) {
    return this.request('/api/documents', {
      method: 'POST', json: true, body: JSON.stringify(payload),
    });
  },
  updateDocument(id, payload) {
    return this.request(`/api/documents/${id}`, {
      method: 'PUT', json: true, body: JSON.stringify(payload),
    });
  },
  // Metadata-only edits (title/status/tags) — no version snapshot, no comment required
  updateMeta(id, payload) {
    return this.request(`/api/documents/${id}`, {
      method: 'PATCH', json: true, body: JSON.stringify(payload),
    });
  },
  deleteDocument(id) {
    return this.request(`/api/documents/${id}`, { method: 'DELETE', json: true });
  },

  // Scratch files (spec §5.2)
  putTemp(id, content, user) {
    return this.request(`/api/documents/${id}/temp`, {
      method: 'PUT', json: true, body: JSON.stringify({ content, user: user || (window.UserSwitcher ? window.UserSwitcher.currentUser() : null) || 'api' }),
    });
  },
  getTemp(id) {
    return this.request(`/api/documents/${id}/temp`, { json: true });
  },
  purgeTemp(id) {
    return this.request(`/api/documents/${id}/temp`, { method: 'DELETE', json: true });
  },

  // History (spec §2.4)
  history(id) {
    return this.request(`/api/documents/${id}/history`, { json: true });
  },
  getVersion(id, ts) {
    return this.request(`/api/documents/${id}/history/${encodeURIComponent(ts)}`, { json: true });
  },
  restoreVersion(id, ts, comment) {
    return this.request(`/api/documents/${id}/history/${ts}/restore`, {
      method: 'POST', json: true, body: JSON.stringify({ comment }),
    });
  },

  forceUnlock(id) {
    return this.request(`/api/documents/${id}/lock/force_unlock`, {
      method: 'POST', json: true, body: '{}',
    });
  },

  // Locking (spec §2.5)
  acquireLock(id) {
    return this.request(`/api/documents/${id}/lock`, {
      method: 'POST', json: true, body: '{}',
    });
  },
  releaseLock(id) {
    return this.request(`/api/documents/${id}/lock/unlock`, {
      method: 'POST', json: true, body: '{}',
    });
  },

  // Images (spec §5.3)
  uploadImage(id, file, description) {
    const form = new FormData();
    form.append('image', file, file.name);
    form.append('description', description);
    return this.request(`/api/documents/${id}/images`, {
      method: 'POST', body: form, // no Content-Type — browser sets boundary
    });
  },
};
