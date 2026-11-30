// Application wiring — all UI is page-local (no browser popups).
// Flow: load list → open doc → acquire lock → edit → scratch-save → commit.
(function () {
  'use strict';

  const $ = (sel) => document.querySelector(sel);

  const state = {
    currentId: null,
    isEditing: false,     // we hold the lock / hold editing rights
    isLockedByOther: false,
    currentTitle: '',
    currentStatus: 'draft',
    currentBody: '',
    scratchTimer: null,
    titleChanged: false,
    filters: { q: '', status: '', tag: '' },
    filterTimer: null,
  };

  const els = {
    docList: $('#doc-list'),
    docCount: $('#doc-count'),
    filterQ: $('#filter-q'),
    filterStatus: $('#filter-status'),
    filterTag: $('#filter-tag'),
    newForm: $('#new-doc-form'),
    newTitle: $('#new-title'),
    newId: $('#new-id'),
    newStatus: $('#new-status'),
    banner: $('#global-banner'),
    empty: $('#editor-empty'),
    view: $('#editor-view'),
    titleInput: $('#doc-title-input'),
    lockState: $('#lock-state'),
    lockBanner: $('#lock-banner'),
    btnLock: $('#btn-lock'),
    btnUnlock: $('#btn-unlock'),
    imagePrompt: $('#image-prompt'),
    imageDesc: $('#image-description'),
    imagePromptForm: $('#image-prompt-form'),
    imageCancel: $('#image-prompt-cancel'),
    textarea: $('#editor-textarea'),
    scratchState: $('#scratch-state'),
    commitComment: $('#commit-comment'),
    commitBtn: $('#btn-commit'),
    historyBtn: $('#btn-history'),
    historyPanel: $('#history-panel'),
    historyList: $('#history-list'),
    historyClose: $('#btn-history-close'),
    deleteBtn: $('#btn-delete'),
    deleteConfirm: $('#btn-delete-confirm'),
  };

  // ---------- banner helpers ----------
  let bannerTimer = null;
  function showBanner(msg, kind = 'error') {
    els.banner.hidden = false;
    els.banner.className = 'global-banner ' + (kind === 'info' ? 'info' : kind === 'warn' ? 'warn' : '');
    els.banner.textContent = msg;
    clearTimeout(bannerTimer);
    if (kind !== 'persistent') bannerTimer = setTimeout(hideBanner, kind === 'info' ? 6000 : 8000);
  }
  function hideBanner() { els.banner.hidden = true; }

  function setScratchState(text, cls) {
    els.scratchState.textContent = text || '';
    els.scratchState.className = 'scratch-state' + (cls ? ' ' + cls : '');
  }

  // ---------- slug helper ----------
  function slugify(s) {
    return s.toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 80);
  }

  // ---------- list ----------
  async function loadList() {
    try {
      const activeFilters = els.filterQ.value.trim() || els.filterStatus.value || els.filterTag.value.trim();
      if (activeFilters) {
        state.filters = {
          q: els.filterQ.value.trim(),
          status: els.filterStatus.value,
          tag: els.filterTag.value.trim(),
        };
      } else {
        state.filters = { q: '', status: '', tag: '' };
      }
      const res = await Api.listDocuments(state.filters);
      const docs = res.documents || [];
      els.docCount.textContent = docs.length ? `(${docs.length})` : '';
      els.docList.innerHTML = '';
      els.docList.classList.toggle('filtered', !!(state.filters.q || state.filters.status || state.filters.tag));
      if (docs.length === 0) {
        const li = document.createElement('li');
        li.className = 'empty';
        const hasFilters = state.filters.q || state.filters.status || state.filters.tag;
        li.textContent = hasFilters ? 'No documents match the current filters.' : 'No documents yet — create one above.';
        els.docList.appendChild(li);
        return;
      }
      for (const d of docs) {
        const li = document.createElement('li');
        if (d.id === state.currentId) li.classList.add('active');
        if (d.lockedBy) li.classList.add('locked-other');
        const title = document.createElement('div');
        title.textContent = d.title || d.id;
        const id = document.createElement('span');
        id.className = 'doc-id';
        id.textContent = d.id + (d.lockedBy ? ' · locked' : '');
        li.appendChild(title);
        li.appendChild(id);
        li.addEventListener('click', () => openDoc(d.id));
        els.docList.appendChild(li);
      }
    } catch (err) {
      showBanner('Failed to load documents: ' + err.message);
    }
  }

  // ---------- open / render doc ----------
  async function openDoc(id) {
    state.currentId = id;
    state.isEditing = false;
    state.isLockedByOther = false;
    state.titleChanged = false;
    hideBanner();
    els.deleteConfirm.hidden = true;
    els.deleteConfirm.classList.add('btn-confirm');

    let doc;
    try {
      doc = await Api.getDocument(id);
    } catch (err) {
      showBanner('Failed to load document: ' + err.message);
      state.currentId = null;
      return;
    }
    state.currentBody = doc.body || '';
    state.currentTitle = doc.title || '';
    state.currentStatus = doc.status || 'draft';

    els.empty.hidden = true;
    els.view.hidden = false;
    els.titleInput.value = state.currentTitle;
    els.commitComment.value = '';
    setScratchState('', '');

    // (re)initialize the editor with the document content
    Editor.init({
      textarea: els.textarea,
      docId: id,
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
    Editor.setValue(state.currentBody);
    updateLockUI(doc);
    updateCommitButton();
    loadHistory();
    loadList();
  }

  function updateLockUI(doc) {
    const lockedBy = doc.lockedBy || '';
    state.isLockedByOther = !!lockedBy;
    if (lockedBy) {
      state.isEditing = false;
      els.lockState.textContent = `Locked by ${lockedBy}`;
      els.lockState.className = 'lock-state locked';
      els.lockBanner.hidden = false;
      els.lockBanner.textContent = 'This document is locked by another user — read-only.';
      els.btnLock.hidden = true;
      els.btnUnlock.hidden = false;
      Editor.setReadOnly(true);
      setScratchState('', '');
    } else {
      els.lockState.textContent = 'Unlocked';
      els.lockState.className = 'lock-state';
      els.lockBanner.hidden = false;
      els.lockBanner.textContent = 'Unlocked — acquire a lock to begin editing.';
      els.btnLock.hidden = false;
      els.btnUnlock.hidden = true;
      Editor.setReadOnly(true);
    }
    updateCommitButton();
  }

  function onEditorChange(content) {
    state.currentBody = content;
    // scratch save only when we hold the lock (isEditing)
    if (!state.isEditing) { setScratchState('', ''); return; }
    setScratchState('Saving scratch…', 'saving');
    clearTimeout(state.scratchTimer);
    state.scratchTimer = setTimeout(() => saveScratch(), 1500);
  }

  async function saveScratch() {
    if (!state.currentId || !state.isEditing) return;
    try {
      await Api.putTemp(state.currentId, state.currentBody, 'api');
      setScratchState('Saved scratch', 'saved');
    } catch (err) {
      setScratchState('Scratch save failed', '');
      showBanner('Scratch save failed: ' + err.message, 'warn');
    }
  }

  // ---------- commit ----------
  function updateCommitButton() {
    const comment = els.commitComment.value.trim();
    els.commitBtn.disabled = !state.isEditing || !comment || !state.currentId;
  }

  async function commit() {
    if (!state.currentId) return;
    const comment = els.commitComment.value.trim();
    if (!comment) return;
    els.commitBtn.disabled = true;
    setScratchState('Committing…', 'saving');
    try {
      const payload = {
        content: Editor.getValue(),
        comment,
        title: els.titleInput.value.trim() || state.currentTitle,
        status: state.currentStatus,
      };
      await Api.updateDocument(state.currentId, payload);
      try { await Api.purgeTemp(state.currentId); } catch (_) {}
      state.currentBody = payload.content;
      state.currentTitle = payload.title;
      setScratchState('Committed', 'saved');
      showBanner('Committed.', 'info');
      await loadList();
      loadHistory();
      updateCommitButton();
    } catch (err) {
      setScratchState('', '');
      showBanner('Commit failed: ' + err.message);
      updateCommitButton();
    }
  }

  // ---------- lock controls ----------
  async function acquireLock() {
    if (!state.currentId) return;
    try {
      await Api.acquireLock(state.currentId);
      state.isEditing = true;
      state.isLockedByOther = false;
      els.lockBanner.hidden = true;
      els.lockState.textContent = 'Locked by you';
      els.lockState.className = 'lock-state mine';
      els.btnLock.hidden = true;
      els.btnUnlock.hidden = false;
      Editor.setReadOnly(false);
      updateCommitButton();
      setScratchState('', '');
    } catch (err) {
      state.isEditing = false;
      els.lockState.textContent = 'Locked by another user';
      els.lockState.className = 'lock-state locked';
      els.lockBanner.hidden = false;
      els.lockBanner.textContent = 'Locked by another user — read-only.';
      Editor.setReadOnly(true);
      showBanner('Lock failed: ' + err.message, 'warn');
      updateCommitButton();
    }
  }

  async function releaseLock() {
    if (!state.currentId) return;
    try {
      await Api.releaseLock(state.currentId);
      state.isEditing = false;
      els.btnLock.hidden = false;
      els.btnUnlock.hidden = true;
      els.lockBanner.hidden = false;
      els.lockBanner.textContent = 'Unlocked — acquire a lock to begin editing.';
      els.lockState.textContent = 'Unlocked';
      els.lockState.className = 'lock-state';
      Editor.setReadOnly(true);
      updateCommitButton();
    } catch (err) {
      showBanner('Release failed: ' + err.message);
    }
  }

  // ---------- delete ----------
  async function deleteDoc() {
    if (!state.currentId) return;
    try {
      await Api.deleteDocument(state.currentId);
      state.currentId = null;
      Editor.destroy();
      els.view.hidden = true;
      els.empty.hidden = false;
      els.deleteConfirm.hidden = true;
      els.deleteBtn.hidden = false;
      loadList();
      showBanner('Document deleted.', 'info');
    } catch (err) {
      showBanner('Delete failed: ' + err.message);
      els.deleteConfirm.hidden = true;
    }
  }

  // ---------- history ----------
  async function loadHistory() {
    if (!state.currentId) return;
    try {
      const res = await Api.history(state.currentId);
      const versions = res.history || [];
      els.historyList.innerHTML = '';
      if (versions.length === 0) {
        const li = document.createElement('li');
        li.textContent = 'No versions yet — commit to create one.';
        els.historyList.appendChild(li);
        return;
      }
      for (const v of [...versions].reverse()) {
        const li = document.createElement('li');
        const ts = document.createElement('span');
        ts.className = 'ts';
        ts.textContent = v.timestamp;
        const comment = document.createElement('span');
        comment.className = 'comment';
        comment.textContent = v.comment || '';
        const btn = document.createElement('button');
        btn.className = 'btn btn-sm';
        btn.textContent = 'Restore';
        btn.addEventListener('click', () => restoreVersion(v.timestamp));
        li.appendChild(ts); li.appendChild(comment); li.appendChild(btn);
        els.historyList.appendChild(li);
      }
    } catch (err) {
      // history failure is non-fatal
      els.historyList.innerHTML = '';
      const li = document.createElement('li');
      li.textContent = 'Failed to load history.';
      els.historyList.appendChild(li);
    }
  }

  async function restoreVersion(ts) {
    if (!state.currentId) return;
    try {
      await Api.restoreVersion(state.currentId, ts, 'restored from history');
      const doc = await Api.getDocument(state.currentId);
      state.currentBody = doc.body;
      Editor.setValue(doc.body);
      els.titleInput.value = doc.title || '';
      showBanner('Version restored.', 'info');
      loadHistory();
    } catch (err) {
      showBanner('Restore failed: ' + err.message);
    }
  }

  // ---------- image prompt wiring ----------
  els.imagePromptForm.addEventListener('submit', (e) => {
    e.preventDefault();
    const desc = els.imageDesc.value.trim();
    Editor.submitImageDescription(desc);
  });
  els.imageCancel.addEventListener('click', () => {
    Editor.cancelImagePrompt();
  });

  // ---------- filters ----------
  function scheduleFilter() {
    clearTimeout(state.filterTimer);
    state.filterTimer = setTimeout(loadList, 200);
  }
  ['input', 'change'].forEach((evt) => {
    els.filterQ.addEventListener(evt, scheduleFilter);
    els.filterTag.addEventListener(evt, scheduleFilter);
    els.filterStatus.addEventListener(evt, scheduleFilter);
  });

  // ---------- new document ----------
  els.newTitle.addEventListener('input', () => {
    // only auto-derive when the user hasn't typed an ID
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
      els.newTitle.value = '';
      els.newId.value = '';
      delete els.newId.dataset.touched;
      els.newStatus.value = 'draft';
      await loadList();
      await openDoc(res.id);
      showBanner('Document created.', 'info');
    } catch (err) {
      showBanner('Create failed: ' + err.message);
    }
  });

  // ---------- wire up buttons ----------
  els.commitBtn.addEventListener('click', commit);
  els.commitComment.addEventListener('input', updateCommitButton);
  els.btnLock.addEventListener('click', acquireLock);
  els.btnUnlock.addEventListener('click', releaseLock);

  // title editing — keep in sync; commit sends the new title
  els.titleInput.addEventListener('input', () => {
    state.titleChanged = true;
    state.currentTitle = els.titleInput.value;
  });

  els.historyBtn.addEventListener('click', () => {
    els.historyPanel.hidden = !els.historyPanel.hidden;
    if (!els.historyPanel.hidden) loadHistory();
  });
  els.historyClose.addEventListener('click', () => { els.historyPanel.hidden = true; });

  els.deleteBtn.addEventListener('click', () => {
    els.deleteBtn.hidden = true;
    els.deleteConfirm.hidden = false;
  });
  els.deleteConfirm.addEventListener('click', deleteDoc);
  els.deleteConfirm.addEventListener('blur', () => { /* stay visible until clicked */ });

  // backdrop: clicking the empty area hides prompts, not the view
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      if (!els.historyPanel.hidden) els.historyPanel.hidden = true;
      if (!els.imagePrompt.hidden) Editor.cancelImagePrompt();
      if (!els.deleteConfirm.hidden) {
        els.deleteConfirm.hidden = true;
        els.deleteBtn.hidden = false;
      }
    }
  });

  // delete confirm — clicking Delete again (btn-delete is hidden) restores;
  // add a small inline cancel by reusing the confirm button's blur to re-show
  els.deleteConfirm.addEventListener('auxclick', () => {});

  // init
  loadList();
})();
