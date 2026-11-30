// Document editing page. Editing is only allowed while the user holds a
// manual checkout (lock). Management sections (tags, status, history,
// delete) live in the management sidebar; all mutations require the checkout
// except read-only viewing of the document.
(function () {
  'use strict';

  const $ = (sel) => document.querySelector(sel);

  const params = new URLSearchParams(location.search);
  const isNew = params.get('new') === '1';
  const docId = params.get('id');

  const els = {
    banner: $('#doc-banner'),
    creationView: $('#creation-view'),
    viewerView: $('#viewer-view'),
    newForm: $('#new-doc-form'),
    newTitle: $('#new-title'),
    newId: $('#new-id'),
    newStatus: $('#new-status'),
    crumbId: $('#doc-crumb-id'),
    titleInput: $('#doc-title-input'),
    statusChip: $('#status-chip'),
    lockChip: $('#lock-chip'),
    lockBanner: $('#lock-banner'),
    textarea: $('#editor-textarea'),
    imagePrompt: $('#image-prompt'),
    imageDesc: $('#image-description'),
    imagePromptForm: $('#image-prompt-form'),
    imageCancel: $('#image-prompt-cancel'),
    scratchState: $('#scratch-state'),
    commitForm: $('#commit-form'),
    commitComment: $('#commit-comment'),
    commitBtn: $('#btn-commit'),
    lockState: $('#lock-state'),
    btnLock: $('#btn-lock'),
    btnUnlock: $('#btn-unlock'),
    statusSelect: $('#status-select'),
    tagChips: $('#tag-chips'),
    tagInput: $('#tag-input'),
    tagAdd: $('#tag-add-btn'),
    metaId: $('#meta-id'),
    metaCreated: $('#meta-created'),
    metaUpdated: $('#meta-updated'),
    metaBy: $('#meta-by'),
    historyList: $('#history-list'),
    btnDelete: $('#btn-delete'),
    btnDeleteConfirm: $('#btn-delete-confirm'),
  };

  const state = {
    currentId: null,
    isEditing: false, // we hold the checkout
    isLockedByOther: false,
    isNew,
    scratchTimer: null,
    title: '',
    status: 'draft',
    tags: [],
    body: '',
    createdAt: '',
    updatedAt: '',
    by: '',
  };

  // ---------- helpers ----------
  let bannerTimer = null;
  function showBanner(msg, kind = 'error') {
    els.banner.hidden = false;
    els.banner.className = 'global-banner ' + (kind === 'info' ? 'info' : kind === 'warn' ? 'warn' : '');
    els.banner.textContent = msg;
    clearTimeout(bannerTimer);
    bannerTimer = setTimeout(() => { els.banner.hidden = true; }, kind === 'info' ? 6000 : 8000);
  }

  function setScratch(text, cls) {
    els.scratchState.textContent = text || '';
    els.scratchState.className = 'scratch-state' + (cls ? ' ' + cls : '');
  }

  function isCheckingOut() { return state.isEditing; }

  // ---------- creation mode ----------
  function initNewMode() {
    els.creationView.hidden = false;
    els.viewerView.hidden = true;
    // keep the ID field in sync with the title unless the user typed one
    els.newTitle.addEventListener('input', () => {
      if (!els.newId.dataset.touched) els.newId.value = slugify(els.newTitle.value);
    });
    els.newId.addEventListener('input', () => { els.newId.dataset.touched = '1'; });

    els.newForm.addEventListener('submit', async (e) => {
      e.preventDefault();
      const title = els.newTitle.value.trim();
      let id = els.newId.value.trim();
      if (!title) { showBanner('Title is required.', 'warn'); return; }
      if (!id) id = slugify(title);
      if (!id) { showBanner('ID is required (or auto-derive it from the title).', 'warn'); return; }
      try {
        const res = await Api.createDocument({ id, title, content: '', status: els.newStatus.value || 'draft' });
        // settle the URL before loading so a refresh re-opens the doc, not the form
        history.replaceState({}, '', `/document.html?id=${encodeURIComponent(res.id)}`);
        await loadDocument(res.id);
        showBanner('Document created — check it out to edit.', 'info');
      } catch (err) {
        showBanner('Create failed: ' + err.message);
      }
    });
    setTimeout(() => els.newTitle.focus(), 50);
  }

  function slugify(s) {
    return s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 80);
  }

  // ---------- document loading ----------
  async function loadDocument(id) {
    let doc;
    try {
      doc = await Api.getDocument(id);
    } catch (err) {
      showBanner('Failed to load document: ' + err.message);
      els.viewerView.hidden = true;
      els.creationView.hidden = false; // fall back to creation view with a hint
      els.newForm.querySelector('h2').textContent = 'Document unavailable';
      return;
    }
    state.currentId = doc.id || id;
    state.body = doc.body || '';
    state.title = doc.title || '';
    state.status = doc.status || 'draft';
    state.tags = Array.isArray(doc.tags) ? [...doc.tags] : [];
    state.isLockedByOther = !!doc.lockedBy;
    document.title = `Mark It Down — ${state.title || state.currentId}`;

    els.creationView.hidden = true;
    els.viewerView.hidden = false;
    els.crumbId.textContent = state.currentId;
    els.titleInput.value = state.title;
    els.statusChip.textContent = state.status === 'published' ? 'Published' : 'Draft';
    els.statusChip.className = 'chip chip-status ' + (state.status === 'published' ? 'chip-published' : 'chip-draft');
    els.statusSelect.value = state.status;
    els.metaId.textContent = state.currentId;

    // best-effort meta for the Details card (list endpoint has no dates per-doc
    // beyond updatedBy; fall back gracefully)
    const listInfo = await getListInfo(state.currentId);
    if (listInfo) {
      state.createdAt = listInfo.createdAt || '';
      state.updatedAt = listInfo.updatedAt || '';
      state.by = listInfo.updatedBy || '';
      els.metaCreated.textContent = state.createdAt ? formatDate(state.createdAt) : '—';
      els.metaUpdated.textContent = state.updatedAt ? formatDate(state.updatedAt) : '—';
      els.metaBy.textContent = state.by || '—';
    } else {
      els.metaCreated.textContent = '—';
      els.metaUpdated.textContent = '—';
      els.metaBy.textContent = '—';
    }

    // initialize the editor
    Editor.init({
      textarea: els.textarea,
      docId: state.currentId,
      onChange: onEditorChange,
      onError: (msg) => showBanner(msg, 'warn'),
      onImagePromptShow: (file) => {
        els.imagePrompt.hidden = false;
        els.imageDesc.value = '';
        setTimeout(() => els.imageDesc.focus(), 30);
      },
      onImagePromptHide: () => { els.imagePrompt.hidden = true; },
      onImageError: (msg) => showBanner(msg, 'warn'),
    });
    Editor.setValue(state.body);

    renderTags();
    applyLockUI(doc.lockedBy || '');
    updateCommitButton();
    loadHistory();
  }

  async function getListInfo(id) {
    try {
      const res = await Api.listDocuments({ q: '', status: '', tag: '' });
      const found = (res.documents || []).find((d) => d.id === id);
      return found || null;
    } catch {
      return null;
    }
  }

  function formatDate(s) {
    const d = new Date(s);
    if (isNaN(d)) return String(s);
    return d.toLocaleString();
  }

  // ---------- lock / checkout ----------
  function applyLockUI(lockedBy) {
    const mine = state.isEditing;
    const other = !!lockedBy;
    state.isLockedByOther = other;
    if (other) {
      state.isEditing = false;
      els.lockChip.hidden = false;
      els.lockChip.textContent = `Locked by ${lockedBy}`;
      els.lockChip.className = 'chip chip-locked';
      els.lockState.textContent = `Locked by ${lockedBy}`;
      els.lockState.className = 'lock-state locked';
      els.lockBanner.hidden = false;
      els.lockBanner.textContent = 'This document is locked by another user — read-only.';
      els.btnLock.hidden = true;
      els.btnUnlock.hidden = true; // hidden; release is not allowed for others
      Editor.setReadOnly(true);
      setScratch('', '');
    } else if (mine) {
      // we hold the checkout
      els.lockChip.hidden = false;
      els.lockChip.textContent = 'Checked out by you';
      els.lockChip.className = 'chip chip-mine';
      els.lockState.textContent = 'Checked out by you';
      els.lockState.className = 'lock-state mine';
      els.lockBanner.hidden = true;
      els.btnLock.hidden = true;
      els.btnUnlock.hidden = false;
      Editor.setReadOnly(false);
      updateCommitButton();
    } else {
      els.lockChip.hidden = true;
      els.lockState.textContent = 'Unlocked';
      els.lockState.className = 'lock-state';
      els.lockBanner.hidden = false;
      els.lockBanner.textContent = 'Not checked out — acquire a checkout to begin editing.';
      els.btnLock.hidden = false;
      els.btnUnlock.hidden = true;
      Editor.setReadOnly(true);
      setScratch('', '');
    }
    updateCommitButton();
  }

  async function acquireLock() {
    if (!state.currentId) return;
    try {
      await Api.acquireLock(state.currentId);
      state.isEditing = true;
      applyLockUI('');
    } catch (err) {
      state.isEditing = false;
      applyLockUI('locked by another user');
      // re-read the doc so the banner/chip reflect reality
      try {
        const doc = await Api.getDocument(state.currentId);
        applyLockUI(doc.lockedBy || '');
      } catch (_) {}
      showBanner('Checkout failed: ' + err.message, 'warn');
    }
  }

  async function releaseLock() {
    if (!state.currentId) return;
    try {
      await Api.releaseLock(state.currentId);
      state.isEditing = false;
      applyLockUI('');
      setScratch('', '');
    } catch (err) {
      showBanner('Release failed: ' + err.message);
    }
  }

  // ---------- scratch ----------
  function onEditorChange(content) {
    state.body = content;
    if (!state.isEditing) { setScratch('', ''); return; }
    setScratch('Saving scratch…', 'saving');
    clearTimeout(state.scratchTimer);
    state.scratchTimer = setTimeout(() => saveScratch(), 1500);
  }

  async function saveScratch() {
    if (!state.currentId || !state.isEditing) return;
    try {
      await Api.putTemp(state.currentId, state.body, 'api');
      setScratch('Scratch saved', 'saved');
    } catch (err) {
      setScratch('Scratch save failed', '');
      showBanner('Scratch save failed: ' + err.message, 'warn');
    }
  }

  // ---------- commit ----------
  function updateCommitButton() {
    const comment = els.commitComment.value.trim();
    els.commitBtn.disabled = !state.isEditing || !comment || !state.currentId;
  }

  els.commitComment.addEventListener('input', updateCommitButton);

  els.commitForm.addEventListener('submit', async (e) => {
    e.preventDefault();
    const comment = els.commitComment.value.trim();
    if (!comment || !state.isEditing || !state.currentId) return;
    els.commitBtn.disabled = true;
    setScratch('Committing…', 'saving');
    try {
      const payload = {
        content: Editor.getValue(),
        comment,
        title: els.titleInput.value.trim() || state.title,
        status: state.status,
      };
      await Api.updateDocument(state.currentId, payload);
      try { await Api.purgeTemp(state.currentId); } catch (_) {}
      state.body = payload.content;
      state.title = payload.title;
      els.titleInput.value = payload.title;
      state.status = payload.status;
      els.statusChip.textContent = state.status === 'published' ? 'Published' : 'Draft';
      els.statusChip.className = 'chip chip-status ' + (state.status === 'published' ? 'chip-published' : 'chip-draft');
      state.updatedAt = new Date().toISOString();
      setScratch('Committed', 'saved');
      showBanner('Committed.', 'info');
      loadHistory();
    } catch (err) {
      setScratch('', '');
      showBanner('Commit failed: ' + err.message);
      updateCommitButton();
    }
  });

  // ---------- tags ----------
  function renderTags() {
    els.tagChips.innerHTML = '';
    for (const tag of state.tags) {
      const chip = document.createElement('span');
      chip.className = 'tag-chip';
      chip.textContent = tag;
      if (state.isEditing) {
        const x = document.createElement('button');
        x.className = 'tag-remove';
        x.textContent = '×';
        x.setAttribute('aria-label', `Remove tag ${tag}`);
        x.type = 'button';
        x.addEventListener('click', () => removeTag(tag));
        chip.appendChild(x);
      }
      els.tagChips.appendChild(chip);
    }
    if (state.tags.length === 0) {
      const empty = document.createElement('span');
      empty.className = 'muted-sm';
      empty.textContent = 'No tags yet.';
      els.tagChips.appendChild(empty);
    }
  }

  async function persistTags(nextTags) {
    const prev = [...state.tags];
    state.tags = nextTags;
    renderTags();
    try {
      await Api.updateMeta(state.currentId, { tags: state.tags });
    } catch (err) {
      state.tags = prev;
      renderTags();
      showBanner('Tag update failed: ' + err.message);
    }
  }

  function addTag() {
    const tag = els.tagInput.value.trim().toLowerCase();
    if (!tag) return;
    if (state.tags.some((t) => t.toLowerCase() === tag)) {
      els.tagInput.value = '';
      return;
    }
    els.tagInput.value = '';
    persistTags([...state.tags, tag]);
  }

  function removeTag(tag) {
    persistTags(state.tags.filter((t) => t !== tag));
  }

  // ---------- metadata edits ----------
  els.titleInput.addEventListener('blur', async () => {
    if (!state.isEditing || !state.currentId) return;
    const raw = els.titleInput.value.trim();
    if (!raw || raw === state.title) { els.titleInput.value = state.title; return; }
    const prev = state.title;
    state.title = raw;
    try {
      await Api.updateMeta(state.currentId, { title: raw });
      document.title = `Mark It Down — ${raw}`;
    } catch (err) {
      state.title = prev;
      els.titleInput.value = prev;
      showBanner('Title update failed: ' + err.message, 'warn');
    }
  });

  els.statusSelect.addEventListener('change', async () => {
    if (!state.isEditing || !state.currentId) { els.statusSelect.value = state.status; return; }
    const next = els.statusSelect.value;
    if (next === state.status) return;
    const prev = state.status;
    state.status = next;
    els.statusChip.textContent = next === 'published' ? 'Published' : 'Draft';
    els.statusChip.className = 'chip chip-status ' + (next === 'published' ? 'chip-published' : 'chip-draft');
    try {
      await Api.updateMeta(state.currentId, { status: next });
      showBanner(`Status set to ${next}.`, 'info');
    } catch (err) {
      state.status = prev;
      els.statusSelect.value = prev;
      els.statusChip.textContent = prev === 'published' ? 'Published' : 'Draft';
      els.statusChip.className = 'chip chip-status ' + (prev === 'published' ? 'chip-published' : 'chip-draft');
      showBanner('Status update failed: ' + err.message, 'warn');
    }
  });

  // ---------- history ----------
  async function loadHistory() {
    if (!state.currentId) return;
    try {
      const res = await Api.history(state.currentId);
      const versions = res.history || [];
      els.historyList.innerHTML = '';
      if (versions.length === 0) {
        const li = document.createElement('li');
        li.className = 'history-empty';
        li.textContent = 'No versions yet — commit to create one.';
        els.historyList.appendChild(li);
        return;
      }
      for (const v of [...versions].reverse()) {
        const li = document.createElement('li');
        li.className = 'history-item';
        const ts = document.createElement('span');
        ts.className = 'history-ts';
        ts.textContent = v.timestamp;
        const comment = document.createElement('span');
        comment.className = 'history-comment';
        comment.textContent = v.comment || '';
        li.appendChild(ts);
        li.appendChild(comment);
        if (state.isEditing) {
          const btn = document.createElement('button');
          btn.className = 'btn btn-outline btn-sm';
          btn.textContent = 'Restore';
          btn.type = 'button';
          btn.addEventListener('click', () => restoreVersion(v.timestamp));
          li.appendChild(btn);
        }
        els.historyList.appendChild(li);
      }
    } catch (_) {
      els.historyList.innerHTML = '';
      const li = document.createElement('li');
      li.className = 'history-empty';
      li.textContent = 'Failed to load history.';
      els.historyList.appendChild(li);
    }
  }

  async function restoreVersion(ts) {
    if (!state.currentId) return;
    try {
      await Api.restoreVersion(state.currentId, ts, 'restored from history');
      const doc = await Api.getDocument(state.currentId);
      state.body = doc.body;
      Editor.setValue(doc.body);
      state.title = doc.title || state.title;
      els.titleInput.value = state.title;
      state.status = doc.status || state.status;
      els.statusChip.textContent = state.status === 'published' ? 'Published' : 'Draft';
      els.statusChip.className = 'chip chip-status ' + (state.status === 'published' ? 'chip-published' : 'chip-draft');
      els.statusSelect.value = state.status;
      showBanner('Version restored.', 'info');
      loadHistory();
    } catch (err) {
      showBanner('Restore failed: ' + err.message);
    }
  }

  // ---------- delete ----------
  els.btnDelete.addEventListener('click', () => {
    if (!state.isEditing) { showBanner('Acquire a checkout before deleting.', 'warn'); return; }
    els.btnDelete.hidden = true;
    els.btnDeleteConfirm.hidden = false;
  });
  els.btnDeleteConfirm.addEventListener('click', async () => {
    if (!state.currentId) return;
    try {
      await Api.deleteDocument(state.currentId);
      location.href = '/';
    } catch (err) {
      showBanner('Delete failed: ' + err.message);
      els.btnDeleteConfirm.hidden = true;
      els.btnDelete.hidden = false;
    }
  });

  // ---------- wire lock buttons ----------
  els.btnLock.addEventListener('click', acquireLock);
  els.btnUnlock.addEventListener('click', releaseLock);

  // ---------- wire tags ----------
  els.tagInput.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && state.isEditing) { e.preventDefault(); addTag(); }
  });
  els.tagAdd.addEventListener('click', () => { if (state.isEditing) addTag(); });

  // ---------- image prompt ----------
  els.imagePromptForm.addEventListener('submit', (e) => {
    e.preventDefault();
    Editor.submitImageDescription(els.imageDesc.value.trim());
  });
  els.imageCancel.addEventListener('click', () => Editor.cancelImagePrompt());

  // ---------- Escape ----------
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      if (!els.imagePrompt.hidden) Editor.cancelImagePrompt();
      if (!els.btnDeleteConfirm.hidden) {
        els.btnDeleteConfirm.hidden = true;
        els.btnDelete.hidden = false;
      }
    }
  });

  // ---------- init ----------
  if (isNew) {
    initNewMode();
  } else if (docId) {
    loadDocument(docId);
  } else {
    showBanner('No document specified.', 'warn');
    history.replaceState({}, '', '/');
    setTimeout(() => { location.href = '/'; }, 1200);
  }

  // keep tag input disabled visually when not editing (CSS class toggles on body)
  function setEditingClass() {
    document.body.classList.toggle('is-editing', state.isEditing);
  }
  setEditingClass();
  // re-evaluate editing state when lock UI changes
  const origApplyLockUI = applyLockUI;
  applyLockUI = function (lockedBy) {
    origApplyLockUI(lockedBy);
    // reflect management section editability
    els.statusSelect.disabled = !state.isEditing;
    els.tagInput.disabled = !state.isEditing;
    els.tagAdd.disabled = !state.isEditing;
    els.titleInput.readOnly = !state.isEditing;
    setEditingClass();
  };
})();
