// Document editing page. Editing is only allowed while the user holds a
// manual checkout (lock). Document sections (tags, history, delete) live in
// the document sidebar; all mutations require the checkout except read-only
// viewing of the document.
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
    newTemplate: $('#new-template'),
    newId: $('#new-id'),
    newDescription: $('#new-description'),
    newTemplatePrefix: $('#new-template-prefix'),
    crumbId: $('#doc-crumb-id'),
    descriptionSection: $('#description-section'),
    sideDescription: $('#side-description'),
    sidePrefix: $('#side-prefix'),
    descriptionActions: $('#description-actions'),
    btnSaveDescription: $('#btn-save-description'),
    titleInput: $('#doc-title-input'),
    lockChip: $('#lock-chip'),
    lockBanner: $('#lock-banner'),
    editorRoot: $('#editor-root'),
    imagePrompt: $('#image-prompt'),
    imageDesc: $('#image-description'),
    imagePromptForm: $('#image-prompt-form'),
    imageCancel: $('#image-prompt-cancel'),
    scratchState: $('#scratch-state'),
    editActivity: $('#edit-activity'),
    btnForceUnlock: $('#btn-force-unlock'),
    historicalBanner: $('#historical-banner'),
    historicalBannerText: $('#historical-banner-text'),
    btnBackCurrent: $('#btn-back-current'),
    commitForm: $('#commit-form'),
    commitComment: $('#commit-comment'),
    commitBtn: $('#btn-commit'),
    lockState: $('#lock-state'),
    btnLock: $('#btn-lock'),
    btnUnlock: $('#btn-unlock'),
    tagChips: $('#tag-chips'),
    pendingTagChips: $('#pending-tag-chips'),
    mandatoryTags: $('#mandatory-tags'),
    tagSuggest: $('#tag-suggest'),
    tagForm: $('#tag-form'),
    sidebarToggle: $('#btn-sidebar'),
    sidebarScrim: $('#sidebar-scrim'),
    tagInput: $('#tag-input'),
    tagAdd: $('#tag-add-btn'),
    metaId: $('#meta-id'),
    metaCreated: $('#meta-created'),
    metaUpdated: $('#meta-updated'),
    metaBy: $('#meta-by'),
    historyList: $('#history-list'),
    btnDelete: $('#btn-delete'),
    btnDeleteConfirm: $('#btn-delete-confirm'),
    sideDeleteCard: $('#side-delete-card'),
    checkoutSection: $('#checkout-section'),
    restoreSection: $('#restore-section'),
    btnRestore: $('#btn-restore'),
    deletedAt: $('#deleted-at'),
    downloadSection: $('#download-section'),
    historySection: $('#history-section'),
    deleteNote: $('#delete-note'),
    commitPanel: $('#commit-panel'),
    fileInput: $('#file-input'),
    addFileBtn: $('#btn-add-file'),
    supplementaryList: $('#supplementary-list'),
    includeSupplementRow: $('#include-supplement-row'),
    includeSupplement: $('#include-supplement'),
    dropOverlay: $('#drop-overlay'),
    downloadFormat: $('#download-format'),
    btnDownload: $('#btn-download'),
    downloadNote: $('#download-note'),
    releaseWarning: $('#release-warning'),
    forceUnlockOverlay: $('#force-unlock-overlay'),
    forceUnlockEyebrow: $('#force-unlock-eyebrow'),
    forceUnlockTitle: $('#force-unlock-title'),
    forceUnlockText: $('#force-unlock-text'),
    forceUnlockActions: $('#force-unlock-actions'),
  };

  const state = {
    currentId: null,
    isEditing: false, // we hold the checkout
    deleted: false,   // the document lives in __DELETED__ (admin-only)
    deletedAt: '',
    isLockedByOther: false,
    isNew,
    scratchTimer: null,
    title: '',
    tags: [],
    body: '',
    savedBody: null,   // last body we saved/synced — used for dirty detection
    dirty: false,      // unsaved changes (typing since last save)
    inScratch: false,  // the editor currently shows the scratch version
    createdAt: '',
    updatedAt: '',
    by: '',
    temp: false,
    tempUser: '',
    tempLastUpdatedAt: '',
    lockExpiresAt: '',
    viewingHistorical: null, // { ts, comment }
    historyCache: new Map(),
    // when the user started editing (for force-unlock detection)
    sessionUpdatedAt: null, // updatedAt when we acquired/held the lock
    sessionAt: null,        // timestamp when the user started editing
    editingLost: false,     // the lock was lost and we surfaced the overlay
    idleWarned: false,      // idle warning shown (cooldown)
    lastActivityAt: null,   // last editor/user activity (idle detection)
    confirmWindowMs: 30000, // confirm-prompt window (seconds -> ms), server-configured
    pendingScratch: null,   // scratch content loaded during loadDocument (not yet displayed)
    supplementary: [],      // supplementary files reported by the server
    description: '',       // plain-text synopsis shown on the homepage
    templatePrefix: '',    // frozen-in prefix from the source template (read-only)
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
    // Prefixes are NOT editable — the hint only tells the user what the
    // template will prepend to their description.
    let prefixByTemplate = new Map();
    async function setPrefixHint() {
      if (!els.newTemplatePrefix) return;
      const name = els.newTemplate ? els.newTemplate.value : '';
      const prefix = name ? (prefixByTemplate.get(name) || '') : '';
      if (prefix) {
        els.newTemplatePrefix.hidden = false;
        els.newTemplatePrefix.textContent = '';
        els.newTemplatePrefix.appendChild(document.createTextNode('Template prefix: '));
        const code = document.createElement('code');
        code.textContent = prefix;
        els.newTemplatePrefix.appendChild(code);
        els.newTemplatePrefix.appendChild(document.createTextNode(' — your description becomes “' + prefix + ': …”'));
      } else {
        els.newTemplatePrefix.hidden = true;
      }
    }
    if (els.newTemplate) els.newTemplate.addEventListener('change', setPrefixHint);

    async function loadTemplates() {
      if (!els.newTemplate) return;
      try {
        const data = await Api.listTemplates();
        const list = data.templates || [];
        const defaultName = data.defaultTemplate || '';
        els.newTemplate.innerHTML = '';
        const blank = document.createElement('option');
        blank.value = '';
        blank.textContent = 'Blank';
        els.newTemplate.appendChild(blank);
        let matched = defaultName === '';
        for (const t of list) {
          const opt = document.createElement('option');
          opt.value = t.name;
          // Prefer the friendly name from the template's sidecar metadata;
          // fall back to the file-based label for older templates.
          opt.textContent = t.displayName || t.label || t.name;
          if (t.name === defaultName) {
            matched = true;
            opt.selected = true;
          }
          els.newTemplate.appendChild(opt);
          prefixByTemplate.set(t.name, t.prefix || '');
        }
        if (!matched) els.newTemplate.value = '';
      } catch (_) {
        /* leave blank-only */
      }
      setPrefixHint();
    }
    loadTemplates();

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
        const res = await Api.createDocument({ id, title, content: '', description: els.newDescription ? els.newDescription.value.trim() : '', template: els.newTemplate ? els.newTemplate.value : '' });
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

  // Restore the normal (non-deleted) sidebar chrome after a previous view.
  function resetNormalUI() {
    if (els.checkoutSection) els.checkoutSection.hidden = false;
    if (els.restoreSection) els.restoreSection.hidden = true;
    if (els.downloadSection) els.downloadSection.hidden = false;
    if (els.historySection) els.historySection.hidden = false;
    if (els.deleteNote) els.deleteNote.hidden = true;
    if (els.sideDeleteCard) els.sideDeleteCard.hidden = !state.isEditing;
    if (els.btnDelete) {
      els.btnDelete.textContent = 'Delete document';
      els.btnDelete.disabled = !state.isEditing;
      els.btnDelete.hidden = false;
    }
    if (els.btnDeleteConfirm) {
      els.btnDeleteConfirm.textContent = 'Confirm delete';
      els.btnDeleteConfirm.hidden = true;
    }
  }

  // Deleted-document UI: checkout → restore; delete → permanent delete.
  function renderDeletedDoc() {
    els.checkoutSection.hidden = true;
    els.restoreSection.hidden = false;
    els.deletedAt.textContent = state.deletedAt ? `Deleted ${formatDate(state.deletedAt)}` : '';
    els.lockState.textContent = 'Deleted';
    els.lockState.className = 'lock-state locked';
    els.editActivity.textContent = '';
    els.lockChip.hidden = false;
    els.lockChip.textContent = 'Deleted';
    els.lockChip.className = 'chip chip-locked';
    els.lockBanner.hidden = false;
    els.lockBanner.textContent = 'This document is deleted — only admins can restore or permanently delete it.';
    els.downloadSection.hidden = true;
    els.historySection.hidden = true;
    // Delete section: permanent delete (admin-only) with a 3s cooldown.
    if (els.sideDeleteCard) els.sideDeleteCard.hidden = false;
    els.btnDelete.textContent = 'Permanently delete';
    els.btnDelete.disabled = false;
    els.btnDelete.hidden = false;
    els.btnDeleteConfirm.textContent = 'Are you sure?';
    els.btnDeleteConfirm.hidden = true;
    els.btnDeleteConfirm.disabled = false;
    els.deleteNote.hidden = false;
    els.deleteNote.textContent = 'Permanently deletes this document and all its history and files. This cannot be undone.';
    setScratch('', '');
    syncSidebarControls();
    updateCommitButton();
  }

  // ---------- document loading ----------
  async function loadDocument(id) {
    let doc;
    try {
      doc = await Api.getDocument(id);
    } catch (err) {
      showBanner('Failed to load document: ' + err.message, 'error');
      els.viewerView.hidden = true;
      els.creationView.hidden = true;
      els.crumbId.textContent = '—';
      return;
    }
    state.currentId = doc.id || id;
    state.body = doc.body || '';
    state.title = doc.title || '';
    state.tags = Array.isArray(doc.tags) ? [...doc.tags] : [];

    // ---- Deleted document: admin-only read-only view with restore /
    // permanent-delete actions. No checkout, scratch, commits or editing.
    if (doc.deleted) {
      state.deleted = true;
      state.deletedAt = doc.deletedAt || '';
      state.createdAt = doc.createdAt || '';
      state.updatedAt = doc.updatedAt || '';
      state.by = doc.updatedBy || '';
      state.supplementary = Array.isArray(doc.supplementary) ? doc.supplementary : [];
      state.isEditing = false;
      state.isLockedByOther = false;
      state.temp = false;
      state.inScratch = false;
      state.pendingScratch = null;
      state.viewingHistorical = null;
      state.sessionAt = null;
      state.sessionUpdatedAt = null;
      state.editingLost = false;
      state.idleWarned = false;
      state.lastActivityAt = null;
      state.lockExpiresAt = '';
      state.savedBody = state.body;
      state.dirty = false;
      document.title = `Mark It Down — ${state.title || state.currentId} (deleted)`;
      els.creationView.hidden = true;
      els.viewerView.hidden = false;
      els.crumbId.textContent = state.currentId;
      els.titleInput.value = state.title;
      els.titleInput.readOnly = true;
      els.metaId.textContent = state.currentId;
      els.metaCreated.textContent = state.createdAt ? formatDate(state.createdAt) : '—';
      els.metaUpdated.textContent = state.updatedAt ? formatDate(state.updatedAt) : '—';
      els.metaBy.textContent = state.by || '—';

      Editor.init({
        container: els.editorRoot,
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
      Editor.setReadOnly(true);

      renderDeletedDoc();
      loadExportOptions();
      renderSupplementary();
      loadTagSuggestions();
      renderTags();
      return;
    }
    state.deleted = false;
    resetNormalUI();

    const me = currentUserName();
    const mine = !!doc.lockedBy && !!me && doc.lockedBy.toLowerCase() === me.toLowerCase();
    state.lockedBy = doc.lockedBy || '';
    state.isLockedByOther = !!doc.lockedBy && !mine;
    state.temp = !!doc.temp;
    state.supplementary = Array.isArray(doc.supplementary) ? doc.supplementary : [];
    state.tempUser = doc.tempUser || '';
    state.tempLastUpdatedAt = doc.tempLastUpdatedAt || '';
    state.lockExpiresAt = doc.lockExpiresAt || '';
    state.viewingHistorical = null;
    state.createdAt = doc.createdAt || '';
    state.updatedAt = doc.updatedAt || '';
    state.by = doc.updatedBy || '';
    state.description = typeof doc.description === 'string' ? doc.description : '';
    state.templatePrefix = typeof doc.templatePrefix === 'string' ? doc.templatePrefix : '';

    // If the user holds the checkout and a scratch file exists, show the
    // scratch version — not current.md — so in-progress edits survive
    // navigation away and back.
    state.inScratch = false;
    state.pendingScratch = null;
    if (mine && state.temp) {
      try {
        const scratch = await Api.getTemp(state.currentId);
        if (scratch && typeof scratch.content === 'string' && scratch.content !== '') {
          state.body = scratch.content;
          state.inScratch = true;
        }
      } catch (_) { /* fall back to current.md */ }
    } else if (!mine && state.temp) {
      // Not holding the checkout — decide the scratch fate below (after the
      // editor is ready): restore-on-unlock or download+purge prompt.
      try {
        const scratch = await Api.getTemp(state.currentId);
        if (scratch && typeof scratch.content === 'string' && scratch.content !== '') {
          state.pendingScratch = scratch.content;
        }
      } catch (_) { /* fall back to current.md */ }
    }

    // Remember when the user started editing (used for force-unlock detection).
    if (mine) {
      state.sessionAt = Date.now();
      state.sessionUpdatedAt = state.updatedAt;
      state.lastActivityAt = Date.now();
    } else {
      state.sessionAt = null;
      state.sessionUpdatedAt = null;
    }
    state.editingLost = false;
    state.idleWarned = false;
    hideHistoricalBanner();
    document.title = `Mark It Down — ${state.title || state.currentId}`;

    els.creationView.hidden = true;
    els.viewerView.hidden = false;

    // record as a recently-worked-on document (drives the home page widget)
    if (typeof window.RecentDocs !== 'undefined') {
      window.RecentDocs.touch({ id: state.currentId, title: state.title, updatedAt: state.updatedAt });
    }

    els.crumbId.textContent = state.currentId;
    els.titleInput.value = state.title;
    els.metaId.textContent = state.currentId;

    els.metaCreated.textContent = state.createdAt ? formatDate(state.createdAt) : '—';
    els.metaUpdated.textContent = state.updatedAt ? formatDate(state.updatedAt) : '—';
    els.metaBy.textContent = state.by || '—';

    state.savedBody = state.body;
    state.dirty = false;

    // initialize the editor
    Editor.init({
      container: els.editorRoot,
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

    // Reset any pending (not-yet-committed) tags and load the suggestion data.
    pendingTags.length = 0;
    loadTagSuggestions();
    renderTags();
    renderSupplementary();

    // Scratch handling when the user is NOT holding the checkout: restore the
    // scratch (auto-checkout) when it is newer than the committed document,
    // otherwise prompt to download + purge it.
    const scratchPending = state.pendingScratch;
    state.pendingScratch = null;
    const mineAtLoad = !!doc.lockedBy && !!currentUserName() && doc.lockedBy.toLowerCase() === currentUserName().toLowerCase();
    if (!mineAtLoad && state.temp && scratchPending) {
      // Viewers cannot check out — never auto-restore a scratch for them.
      if (isViewer()) {
        applyLockUI(doc.lockedBy || '');
        updateCommitButton();
        loadHistory();
        return;
      }
      const meta = scratchMeta();
      const otherLocked = someoneElseLocked();
      if (!meta.scratchMine) {
        // Scratch belongs to someone else — leave it alone, view read-only.
        applyLockUI(doc.lockedBy || '');
        updateCommitButton();
        loadHistory();
        return;
      }
      if (!otherLocked && meta.scratchNewer) {
        await autoRestoreScratch(scratchPending, meta, otherLocked);
        loadHistory();
        return;
      }
      applyLockUI(doc.lockedBy || '');
      updateCommitButton();
      loadHistory();
      showScratchPrompt(otherLocked, meta);
      return;
    }
    applyLockUI(doc.lockedBy || '');
    updateCommitButton();
    loadHistory();
  }

  // Auto-checkout after restoring the scratch version: re-acquire the
  // checkout and load the scratch into the editor.
  async function autoRestoreScratch(scratch, meta, otherLocked) {
    try {
      await Api.acquireLock(state.currentId);
    } catch (err) {
      showBanner('Could not restore the checkout: ' + err.message + ' — your temporary version is still saved.', 'warn');
      applyLockUI(state.lockedBy || '');
      showScratchPrompt(otherLocked, meta);
      return;
    }
    state.lockedBy = currentUserName();
    state.isEditing = true;
    state.sessionAt = Date.now();
    state.sessionUpdatedAt = state.updatedAt;
    state.lastActivityAt = Date.now();
    state.editingLost = false;
    state.idleWarned = false;
    state.body = scratch;
    state.inScratch = true;
    state.savedBody = state.body;
    state.dirty = false;
    Editor.setValue(state.body);
    applyLockUI(state.lockedBy);
    updateCommitButton();
    showBanner('Your document was restored from your temporary version.', 'info');
  }

  // Prompt (overlay) to download the temporary version and purge it.
  // Not dismissible via Enter or click-outside — the user must choose.
  function showScratchPrompt(otherLocked, meta) {
    forceUnlockMode = 'scratch';
    const stale = meta && !meta.scratchNewer;
    const reason = otherLocked
      ? 'Someone else has the document checked out.'
      : stale
        ? 'Your temporary version is older than the committed document.'
        : 'Your temporary version is still saved.';
    const eyebrow = 'Temporary version saved';
    const title = 'Your changes are still in the temporary version';
    const text = reason + ' Download a markdown copy of your temporary version to keep it. The temporary version will then be purged.';
    let confirmArmed = false;

    function renderButtons() {
      showForceUnlockOverlay({
        eyebrow,
        title,
        text,
        dismissable: false,
        buttons: [
          {
            label: 'I want to keep it (Download & purge)',
            primary: true,
            onClick: async () => {
              hideForceUnlockOverlay();
              await downloadScratchAndPurge();
            },
          },
          {
            label: confirmArmed ? 'Are you sure?' : 'Just delete it (purge only)',
            primary: confirmArmed,
            onClick: async () => {
              if (!confirmArmed) {
                confirmArmed = true;
                renderButtons();
                return;
              }
              hideForceUnlockOverlay();
              await purgeTempOnly();
            },
          },
        ],
      });
    }

    renderButtons();
  }

  // Purge the temporary version without downloading it.
  async function purgeTempOnly() {
    if (!state.currentId) return;
    try {
      await Api.purgeTemp(state.currentId);
      state.temp = false;
      state.tempUser = '';
      state.tempLastUpdatedAt = '';
      state.inScratch = false;
      showBanner('Temporary version purged.', 'info');
      await loadDocument(state.currentId);
    } catch (err) {
      showBanner('Temporary version purge failed: ' + err.message, 'warn');
    }
  }

  function formatDate(s) {
    const d = new Date(s);
    if (isNaN(d)) return String(s);
    return d.toLocaleString();
  }

  // ---------- historical view ----------
  function showHistoricalBanner(ts, comment) {
    els.historicalBannerText.textContent = `Viewing historical version ${ts}${comment ? ` — ${comment}` : ''} — read only.`;
    els.historicalBanner.hidden = false;
  }

  function hideHistoricalBanner() {
    if (els.historicalBanner) els.historicalBanner.hidden = true;
  }

  function backToCurrent() {
    if (!state.viewingHistorical) return;
    state.viewingHistorical = null;
    hideHistoricalBanner();
    Editor.setValue(state.body);
    document.querySelectorAll('.history-item.is-viewing').forEach((el) => el.classList.remove('is-viewing'));
    applyLockUI(state.lockedBy || '');
  }

  async function showHistorical(ts, comment) {
    if (!state.currentId) return;
    try {
      const res = await Api.getVersion(state.currentId, ts);
      const body = res && typeof res.body === 'string' ? res.body : '';
      state.viewingHistorical = { ts, comment: comment || '' };
      hideHistoricalBanner();
      showHistoricalBanner(ts, comment || '');
      Editor.setValue(body);
      Editor.setReadOnly(true);
      setScratch('', '');
      updateCommitButton();
      document.querySelectorAll('.history-item.is-viewing').forEach((el) => el.classList.remove('is-viewing'));
      const item = document.querySelector(`.history-item[data-ts="${CSS.escape(ts)}"]`);
      if (item) item.classList.add('is-viewing');
    } catch (err) {
      showBanner('Failed to open version: ' + err.message, 'warn');
    }
  }

  // ---------- lock / checkout ----------
  function formatRelative(s) {
    if (!s) return '';
    const d = new Date(s);
    if (isNaN(d)) return '';
    const diff = d.getTime() - Date.now();
    const abs = Math.abs(diff);
    const mins = Math.round(abs / 60000);
    let rel;
    if (abs < 60000) rel = 'just now';
    else if (mins < 60) rel = diff > 0 ? `in ${mins} min` : `${mins} min ago`;
    else if (mins < 60 * 24) rel = `${Math.round(mins / 60)} h ago`;
    else rel = `${Math.round(mins / 60 / 24)} d ago`;
    return `${d.toLocaleString()} (${rel})`;
  }

  function renderActivity() {
    if (!els.editActivity) return;
    const claims = [];
    if (state.temp && state.tempUser) {
      claims.push(`Actively being edited by ${state.tempUser}`);
      if (state.tempLastUpdatedAt) claims.push(`last updated ${formatRelative(state.tempLastUpdatedAt)}`);
    } else if (state.temp) {
      claims.push('Actively being edited');
      if (state.tempLastUpdatedAt) claims.push(`last updated ${formatRelative(state.tempLastUpdatedAt)}`);
    }
    if (state.lockExpiresAt) {
      const d = new Date(state.lockExpiresAt);
      if (!isNaN(d)) {
        claims.push(d > new Date() ? `Locked — will be released by system ${formatRelative(state.lockExpiresAt)}` : 'Lock expired — will be released by system');
      }
    }
    els.editActivity.textContent = claims.join(' · ');
    els.editActivity.classList.toggle('active', claims.length > 0);
  }

  function isAdmin() {
    return typeof window.UserSwitcher !== 'undefined' && window.UserSwitcher.currentRole && window.UserSwitcher.currentRole() === 'admin';
  }

  function isViewer() {
    return typeof window.UserSwitcher !== 'undefined' && window.UserSwitcher.currentRole && window.UserSwitcher.currentRole() === 'viewer';
  }

  function updateForceUnlockButton() {
    if (!els.btnForceUnlock) return;
    const show = isAdmin() && !!(state.isLockedByOther || state.isEditing);
    els.btnForceUnlock.hidden = !show;
  }

  function currentUserName() {
    if (typeof window.UserSwitcher === 'undefined' || !window.UserSwitcher.currentUser) return '';
    return window.UserSwitcher.currentUser() || '';
  }

  // Metadata-based scratch facts used to decide restore/prompt behavior.
  // Uses the document's updatedAt (when current.md was last updated) and the
  // scratch's lastUpdatedAt (when the temp file was last updated).
  function scratchMeta() {
    const me = currentUserName();
    const scratchExists = !!state.temp;
    // 'api' means unknown/legacy attribution (scratches written before the
    // user was recorded); treat those as mine so in-progress edits aren't
    // silently abandoned.
    const scratchMine = scratchExists &&
      (!state.tempUser || String(state.tempUser).toLowerCase() === (me || '').toLowerCase() || String(state.tempUser).toLowerCase() === 'api');
    const scratchNewer = scratchExists && !!state.tempLastUpdatedAt && !!state.updatedAt &&
      new Date(state.tempLastUpdatedAt).getTime() > new Date(state.updatedAt).getTime();
    return { scratchExists, scratchMine, scratchNewer };
  }

  function someoneElseLocked() {
    const me = currentUserName();
    return !!state.lockedBy && !!me && state.lockedBy.toLowerCase() !== me.toLowerCase();
  }

  // lockedBy is the authoritative owner (server-reported). The three modes:
  //  - server says we hold it (lockedBy == current user) → mine
  //  - server says someone else holds it → other
  //  - server says nothing → unlocked
  // The fresh-acquire path is handled explicitly in acquireLock (it renders
  // the mine branch without waiting for the next server round-trip).
  function applyLockUI(lockedBy) {
    const me = currentUserName();
    const mine = !!lockedBy && !!me && lockedBy.toLowerCase() === me.toLowerCase();
    const other = !!lockedBy && !mine;
    state.isEditing = mine;
    state.isLockedByOther = other;
    if (other) {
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
      renderMineUI();
    } else {
      els.lockChip.hidden = true;
      els.lockState.textContent = 'Unlocked';
      els.lockState.className = 'lock-state';
      els.lockBanner.hidden = false;
      if (isViewer()) {
        els.lockBanner.textContent = 'Viewers can read — checkout requires the editor role.';
        els.btnLock.hidden = true;
      } else {
        els.lockBanner.textContent = 'Not checked out — acquire a checkout to begin editing.';
        els.btnLock.hidden = false;
      }
      els.btnUnlock.hidden = true;
      Editor.setReadOnly(true);
      setScratch('', '');
    }
    renderActivity();
    updateForceUnlockButton();
    updateCommitButton();
  }

  // Renders the "we hold the checkout" UI branch (shared by the acquire path
  // and the server-derived mine branch).
  function renderMineUI() {
    state.isEditing = true;
    state.isLockedByOther = false;
    els.lockChip.hidden = false;
    els.lockChip.textContent = 'Checked out by you';
    els.lockChip.className = 'chip chip-mine';
    els.lockState.textContent = 'Checked out by you';
    els.lockState.className = 'lock-state mine';
    els.lockBanner.hidden = true;
    els.btnLock.hidden = true;
    els.btnUnlock.hidden = false;
    Editor.setReadOnly(false);
    syncSidebarControls();
    updateCommitButton();
  }

  // Enables/disables the checkout-gated sidebar controls and the CSS class
  function renderDescription() {
    if (!els.sideDescription) return;
    if (els.descriptionSection) els.descriptionSection.hidden = !!state.deleted;
    if (document.activeElement !== els.sideDescription) {
      els.sideDescription.value = state.description || '';
    }
    if (els.sidePrefix) {
      if (state.templatePrefix) {
        els.sidePrefix.hidden = false;
        els.sidePrefix.textContent = '';
        els.sidePrefix.appendChild(document.createTextNode('Template prefix: '));
        const code = document.createElement('code');
        code.textContent = state.templatePrefix;
        els.sidePrefix.appendChild(code);
        els.sidePrefix.appendChild(document.createTextNode(' (read-only)'));
      } else {
        els.sidePrefix.hidden = true;
      }
    }
    const editable = state.isEditing && !state.deleted;
    els.sideDescription.disabled = !editable;
    const dirty = (els.sideDescription.value || '') !== (state.description || '');
    if (els.descriptionActions) els.descriptionActions.hidden = !(editable && dirty);
  }

  if (els.sideDescription) {
    els.sideDescription.addEventListener('input', () => { renderDescription(); });
  }
  if (els.btnSaveDescription) {
    els.btnSaveDescription.addEventListener('click', async () => {
      if (!state.currentId) return;
      const text = (els.sideDescription.value || '').trim();
      if (text === (state.description || '')) { renderDescription(); return; }
      const btn = els.btnSaveDescription;
      btn.disabled = true;
      try {
        const res = await Api.updateMeta(state.currentId, { description: text });
        if (res && typeof res.description === 'string') state.description = res.description;
        else state.description = text;
        if (res && typeof res.templatePrefix === 'string') state.templatePrefix = res.templatePrefix;
        els.sideDescription.value = state.description;
        renderDescription();
        showBanner('Description saved.', 'info');
      } catch (err) {
        showBanner('Failed to save description: ' + err.message);
      } finally {
        btn.disabled = false;
      }
    });
  }

  // that drives the "is editing" styling. Call this from any path that flips
  // state.isEditing — otherwise the sidebar stays disabled until the next
  // poll re-renders the lock UI.
  function syncSidebarControls() {
    els.tagInput.disabled = !state.isEditing;
    els.tagAdd.disabled = !state.isEditing;
    els.titleInput.readOnly = !state.isEditing;
    // Re-render chips: remove buttons only while the checkout is held.
    renderTags();
    // tags form only while checked out — tags always display
    if (els.tagForm) els.tagForm.hidden = !state.isEditing;
    renderDescription();
    // commit form appears only while checked out
    if (els.commitPanel) els.commitPanel.hidden = !state.isEditing;
    if (state.deleted) {
      // Deleted documents live in the trash: actions are restore /
      // permanent-delete (handled separately) and the commit/tags/files
      // controls stay disabled.
      if (els.addFileBtn) els.addFileBtn.hidden = true;
      setEditingClass();
      return;
    }
    // Delete is destructive — only shown while we hold the checkout.
    if (els.sideDeleteCard) els.sideDeleteCard.hidden = !state.isEditing;
    els.btnDelete.disabled = !state.isEditing;
    // Supplementary file uploads require the checkout — the button is only
    // shown while checked out (drag-and-drop is likewise blocked).
    if (els.addFileBtn) els.addFileBtn.hidden = !state.isEditing;
    if (!state.isEditing) {
      // reset any armed confirm state
      els.btnDeleteConfirm.hidden = true;
      els.btnDelete.hidden = false;
    }
    setEditingClass();
  }

  async function acquireLock() {
    if (!state.currentId) return;
    cancelReleaseArm();
    try {
      await Api.acquireLock(state.currentId);
      state.lockedBy = currentUserName();
      renderMineUI();
      state.sessionAt = Date.now();
      state.sessionUpdatedAt = state.updatedAt;
      state.lastActivityAt = Date.now();
      state.editingLost = false;
      state.idleWarned = false;
    } catch (err) {
      state.isEditing = false;
      // re-read the doc so the banner/chip reflect reality
      try {
        const doc = await Api.getDocument(state.currentId);
        applyLockUI(doc.lockedBy || '');
      } catch (_) {
        applyLockUI('');
      }
      showBanner('Checkout failed: ' + err.message, 'warn');
    }
  }

  let releaseArmed = false;
  let releaseTimer = null;
  let releaseCountdown = null;

  function cancelReleaseArm() {
    releaseArmed = false;
    clearInterval(releaseTimer);
    clearInterval(releaseCountdown);
    releaseTimer = null;
    releaseCountdown = null;
    els.releaseWarning.hidden = true;
    els.btnUnlock.disabled = false;
    els.btnUnlock.textContent = 'Release checkout';
  }

  function armRelease() {
    releaseArmed = true;
    const dirty = state.dirty;
    const msg = dirty
      ? 'You have unsaved changes — releasing the checkout will lose them. Click Confirm release after the 3-second countdown to release.'
      : 'Releasing the checkout will lose any unsaved changes. Click Confirm release after the 3-second countdown to release.';
    els.releaseWarning.textContent = msg;
    els.releaseWarning.hidden = false;
    let remaining = 3;
    els.btnUnlock.disabled = true;
    els.btnUnlock.textContent = `Confirm release in ${remaining}s…`;
    releaseTimer = setInterval(() => {
      remaining--;
      if (remaining <= 0) {
        clearInterval(releaseTimer);
        releaseTimer = null;
        els.btnUnlock.disabled = false;
        els.btnUnlock.textContent = 'Confirm release';
      } else {
        els.btnUnlock.textContent = `Confirm release in ${remaining}s…`;
      }
    }, 1000);
  }

  async function releaseLock() {
    if (!state.currentId) return;
    if (!releaseArmed) {
      armRelease();
      return;
    }
    cancelReleaseArm();
    try {
      await Api.releaseLock(state.currentId);
      state.isEditing = false;
      cancelReleaseArm();
      applyLockUI('');
      setScratch('', '');
      state.dirty = false;
      state.inScratch = false;
    } catch (err) {
      showBanner('Release failed: ' + err.message);
    }
  }

  // ---------- scratch ----------
  function onEditorChange(content) {
    if (state.viewingHistorical) return;
    state.body = content;
    state.dirty = true;
    state.inScratch = true;
    state.lastActivityAt = Date.now();
    if (!state.isEditing) { setScratch('', ''); return; }
    setScratch('Saving temporary…', 'saving');
    clearTimeout(state.scratchTimer);
    state.scratchTimer = setTimeout(() => saveScratch(), 1500);
  }

  async function saveScratch() {
    if (!state.currentId || !state.isEditing) return;
    const contentSent = state.body;
    try {
      await Api.putTemp(state.currentId, contentSent);
      // Only clear dirty if the user hasn't typed while we were saving.
      if (state.body === contentSent) {
        state.dirty = false;
        state.savedBody = contentSent;
      }
      if (releaseArmed && els.releaseWarning && !els.releaseWarning.hidden) {
        els.releaseWarning.textContent = 'Releasing the checkout will lose any unsaved changes. Click Confirm release after the 3-second countdown to release.';
      }
      setScratch('Temporary saved', 'saved');
    } catch (err) {
      setScratch('Temporary save failed', '');
      showBanner('Temporary save failed: ' + err.message, 'warn');
    }
  }

  // ---------- commit ----------
  function updateCommitButton() {
    const comment = els.commitComment.value.trim();
    els.commitBtn.disabled = !state.isEditing || !comment || !state.currentId || !!state.viewingHistorical;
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
      };
      // Optimistic concurrency: the server rejects the commit when the
      // document changed since this session checked it out (409).
      if (state.sessionUpdatedAt) payload.baseUpdatedAt = state.sessionUpdatedAt;
      await Api.updateDocument(state.currentId, payload);
      try { await Api.purgeTemp(state.currentId); } catch (_) {}
      state.body = payload.content;
      state.savedBody = payload.content;
      state.dirty = false;
      state.title = payload.title;
      els.titleInput.value = payload.title;
      state.updatedAt = new Date().toISOString();
      state.sessionUpdatedAt = state.updatedAt; // next commit bases on the new state
      setScratch('Committed', 'saved');
      els.commitComment.value = '';
      updateCommitButton();
      showBanner('Committed.', 'info');
      loadHistory();
    } catch (err) {
      setScratch('', '');
      if (err.status === 409) {
        showCommitConflictOverlay();
      } else {
        showBanner('Commit failed: ' + err.message);
      }
      updateCommitButton();
    }
  });

  // The document changed since this checkout (someone else committed).
  // The user's work is still in the scratch version — offer to keep it or
  // discard it, then reload the committed state.
  function showCommitConflictOverlay() {
    showForceUnlockOverlay({
      eyebrow: 'Checkout conflict',
      title: 'The document was modified while you were away',
      text: 'Someone committed a new version since you checked the document out. Your changes are still in the temporary version — download a copy to keep them, or discard them and reload the committed version.',
      dismissable: false,
      buttons: [
        {
          label: 'Keep my changes (Download & reload)',
          primary: true,
          onClick: async () => {
            hideForceUnlockOverlay();
            await downloadScratchAndPurge();
          },
        },
        {
          label: 'Discard my changes & reload',
          onClick: async () => {
            hideForceUnlockOverlay();
            await purgeTempOnly();
          },
        },
      ],
    });
  }

  // ---------- tags ----------
  // Pending tags are locked-in but not yet persisted (space bar or a
  // suggestion picks one). Enter / Add commits the whole pending set.
  const pendingTags = [];
  let tagSuggestions = []; // library + system + mandatory tags for suggestions
  let tagMandatory = [];  // mandatory tags (shown as required, enforced server-side)
  let tagSuggestActive = -1;
  let tagSuggestionsVisible = false;

  function normTag(raw) {
    return (raw || '').trim().toLowerCase().replace(/\s+/g, '-').replace(/^-+|-+$/g, '');
  }

  function chosenTags() {
    const committed = state.tags.map((t) => t.toLowerCase());
    return committed.concat(pendingTags.map((t) => t.toLowerCase()));
  }

  function filterSuggestions(prefix) {
    const needle = normTag(prefix);
    if (!needle) return [];
    const chosen = new Set(chosenTags());
    const out = [];
    for (const t of tagSuggestions) {
      if (chosen.has(t)) continue;
      if (t.includes(needle)) out.push(t);
    }
    return out.slice(0, 8);
  }

  function renderTagSuggestions() {
    const input = els.tagInput;
    const list = els.tagSuggest;
    if (!list) return;
    const active = tagSuggestionsVisible && els.tagInput.value.trim().length > 0 ? filterSuggestions(els.tagInput.value) : [];
    if (active.length === 0) {
      list.hidden = true;
      list.innerHTML = '';
      input.setAttribute('aria-expanded', 'false');
      tagSuggestActive = -1;
      return;
    }
    list.innerHTML = '';
    active.forEach((tag, i) => {
      const li = document.createElement('li');
      li.className = 'tag-suggest-item' + (i === tagSuggestActive ? ' is-active' : '');
      li.role = 'option';
      li.textContent = tag;
      li.addEventListener('mousedown', (e) => {
        e.preventDefault();
        lockInPending(tag);
      });
      list.appendChild(li);
    });
    list.hidden = false;
    input.setAttribute('aria-expanded', 'true');
  }

  function renderPendingTags() {
    const wrap = els.pendingTagChips;
    if (!wrap) return;
    wrap.innerHTML = '';
    if (pendingTags.length === 0) {
      wrap.hidden = true;
      return;
    }
    wrap.hidden = false;
    for (const tag of pendingTags) {
      const chip = document.createElement('span');
      chip.className = 'tag-chip pending';
      chip.textContent = tag;
      if (state.isEditing) {
        const x = document.createElement('button');
        x.className = 'tag-remove';
        x.textContent = '×';
        x.setAttribute('aria-label', `Remove pending tag ${tag}`);
        x.type = 'button';
        x.addEventListener('click', () => {
          pendingTags.splice(pendingTags.indexOf(tag), 1);
          renderPendingTags();
          renderTagSuggestions();
          updateCommitButton();
        });
        chip.appendChild(x);
      }
      wrap.appendChild(chip);
    }
  }

  function renderMandatoryTags() {
    const wrap = els.mandatoryTags;
    if (!wrap) return;
    wrap.innerHTML = '';
    if (!tagMandatory || tagMandatory.length === 0) {
      wrap.hidden = true;
      return;
    }
    wrap.hidden = false;
    const committed = new Set(state.tags.map((t) => t.toLowerCase()));
    const pending = new Set(pendingTags.map((t) => t.toLowerCase()));
    const title = document.createElement('span');
    title.className = 'mandatory-tags-label muted-sm';
    title.textContent = 'Required:';
    wrap.appendChild(title);
    for (const tag of tagMandatory) {
      const have = committed.has(tag) || pending.has(tag);
      const chip = document.createElement('span');
      chip.className = 'mandatory-tag' + (have ? ' is-met' : ' is-missing');
      chip.textContent = tag;
      chip.title = have ? 'Required — present' : 'Required — missing';
      wrap.appendChild(chip);
    }
  }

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
    renderPendingTags();
    renderMandatoryTags();
    renderTagSuggestions();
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
      throw err;
    }
  }

  async function commitPendingTags() {
    // Lock in the tag currently in the input (if any) and commit everything.
    const typed = normTag(els.tagInput.value);
    if (typed && !state.tags.includes(typed) && !pendingTags.includes(typed)) {
      pendingTags.push(typed);
    }
    els.tagInput.value = '';
    renderTagSuggestions();
    if (pendingTags.length === 0) return;
    const next = [...state.tags, ...pendingTags];
    const pending = [...pendingTags];
    pendingTags.length = 0;
    renderPendingTags();
    try {
      await persistTags(next);
      renderMandatoryTags();
    } catch (_) {
      // persistTags re-rendered; restore the pending set so the user can fix
      pendingTags.push(...pending);
      renderPendingTags();
      renderMandatoryTags();
    }
  }

  function lockInPending(tag) {
    tag = normTag(tag);
    if (!tag) return;
    if (state.tags.map((t) => t.toLowerCase()).includes(tag) || pendingTags.includes(tag)) {
      els.tagInput.value = '';
      renderTagSuggestions();
      return;
    }
    pendingTags.push(tag);
    els.tagInput.value = '';
    renderPendingTags();
    renderMandatoryTags();
    renderTagSuggestions();
    tagSuggestActive = -1;
    updateCommitButton();
  }

  function removeTag(tag) {
    if (!state.isEditing) return;
    persistTags(state.tags.filter((t) => t !== tag)).catch(() => {});
  }

  async function loadTagSuggestions() {
    try {
      const data = await Api.listTags();
      tagSuggestions = Array.isArray(data.existingTags) ? data.existingTags : [];
      tagMandatory = Array.isArray(data.mandatoryTags) ? data.mandatoryTags : [];
    } catch (_) {
      tagSuggestions = [];
      tagMandatory = [];
    }
    renderMandatoryTags();
    renderTagSuggestions();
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
        li.setAttribute('data-ts', v.timestamp);
        li.title = 'Click to view this version (read-only)';
        li.addEventListener('click', () => showHistorical(v.timestamp, v.comment || ''));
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
          btn.addEventListener('click', (e) => {
            e.stopPropagation();
            if (state.viewingHistorical) backToCurrent();
            restoreVersion(v.timestamp);
          });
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
    if (state.viewingHistorical) backToCurrent();
    try {
      await Api.restoreVersion(state.currentId, ts, 'restored from history');
      const doc = await Api.getDocument(state.currentId);
      state.body = doc.body;
      state.savedBody = doc.body;
      state.dirty = false;
      Editor.setValue(doc.body);
      state.title = doc.title || state.title;
      els.titleInput.value = state.title;
      showBanner('Version restored.', 'info');
      loadHistory();
      loadDocument(state.currentId);
    } catch (err) {
      showBanner('Restore failed: ' + err.message);
    }
  }

  // ---------- delete / restore ----------
  // Deleted documents (admin view): restore brings the document back into the
  // library; "Permanently delete" requires a 3-second cooldown and a second
  // click to confirm.
  let permanentCooldownTimer = null;
  let permanentCooldownRemaining = 0;

  function cancelPermanentCooldown() {
    if (permanentCooldownTimer) {
      clearInterval(permanentCooldownTimer);
      permanentCooldownTimer = null;
    }
    permanentCooldownRemaining = 0;
  }

  function startPermanentCooldown() {
    const btn = els.btnDelete;
    const confirmBtn = els.btnDeleteConfirm;
    if (permanentCooldownTimer) return;
    permanentCooldownRemaining = 3;
    btn.disabled = true;
    confirmBtn.hidden = true;
    btn.textContent = `Wait ${permanentCooldownRemaining}s…`;
    permanentCooldownTimer = setInterval(() => {
      permanentCooldownRemaining -= 1;
      if (permanentCooldownRemaining <= 0) {
        cancelPermanentCooldown();
        btn.disabled = false;
        btn.textContent = 'Are you sure?';
        return;
      }
      btn.textContent = `Wait ${permanentCooldownRemaining}s…`;
    }, 1000);
  }

  async function doPermanentDelete() {
    if (!state.currentId || !state.deleted) return;
    cancelPermanentCooldown();
    const btn = els.btnDelete;
    btn.disabled = true;
    btn.textContent = 'Deleting…';
    try {
      await Api.permanentDeleteDocument(state.currentId);
      location.href = '/';
    } catch (err) {
      showBanner('Permanent deletion failed: ' + err.message);
      btn.disabled = false;
      btn.textContent = 'Permanently delete';
    }
  }

  els.btnDelete.addEventListener('click', () => {
    if (state.deleted) {
      const btn = els.btnDelete;
      if (btn.textContent === 'Are you sure?') {
        doPermanentDelete();
        return;
      }
      startPermanentCooldown();
      return;
    }
    if (!state.isEditing) { showBanner('Acquire a checkout before deleting.', 'warn'); return; }
    els.btnDelete.hidden = true;
    els.btnDeleteConfirm.hidden = false;
    els.btnDeleteConfirm.textContent = 'Confirm delete';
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

  if (els.btnRestore) {
    els.btnRestore.addEventListener('click', async () => {
      if (!state.currentId) return;
      els.btnRestore.disabled = true;
      els.btnRestore.textContent = 'Restoring…';
      try {
        await Api.restoreDocument(state.currentId);
        showBanner('Document restored.', 'info');
        location.href = `/document.html?id=${encodeURIComponent(state.currentId)}`;
      } catch (err) {
        showBanner('Restore failed: ' + err.message);
        els.btnRestore.disabled = false;
        els.btnRestore.textContent = 'Restore document';
      }
    });
  }

  // ---------- download ----------
  async function loadExportOptions() {
    try {
      const data = await Api.exportOptions();
      const opt = document.getElementById('download-pdf-option');
      if (opt) opt.hidden = !data.pdf;
    } catch (_) { /* leave pdf option hidden */ }
  }
  loadExportOptions();

  function triggerBlobDownload(blob, filename) {
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 5000);
  }

  // ---------- supplementary files ----------
  function renderSupplementary() {
    const list = els.supplementaryList;
    if (!list) return;
    list.innerHTML = '';
    const files = state.supplementary || [];
    if (files.length === 0) {
      const li = document.createElement('li');
      li.className = 'supplementary-empty';
      li.textContent = 'No supplementary files yet.';
      list.appendChild(li);
    } else {
      for (const f of files) {
        const li = document.createElement('li');
        li.className = 'supplementary-file';
        const a = document.createElement('a');
        a.href = `/api/documents/${encodeURIComponent(state.currentId)}/supplementary/${encodeURIComponent(f.name)}`;
        a.target = '_blank';
        a.rel = 'noopener';
        a.textContent = f.name;
        a.title = `${f.name} (${Math.round((f.sizeBytes || 0) / 1024)} KB)`;
        li.appendChild(a);
        list.appendChild(li);
      }
    }
    if (els.includeSupplementRow) {
      const has = files.length > 0;
      els.includeSupplementRow.hidden = !has;
      if (has) {
        const label = els.includeSupplementRow.querySelector(':scope > span, :scope > text');
      }
    }
  }

  // Scroll the editor to the very bottom (browser clamps the scroll). The
  // link is appended at the end of the body, so the viewport follows it.
  function scrollEditorToEnd() {
    try {
      const inst = Editor.getInstance();
      if (inst && typeof inst.setScrollTop === 'function') {
        inst.setScrollTop(1e9);
      }
    } catch (_) {}
  }

  // Append the link at the bottom of the document (inserting at the caret
  // would split the document's markdown mid-paragraph) and make it obvious
  // where it landed by scrolling the editor to the bottom.
  function appendSupplementaryLink(text, href) {
    const link = `[${text}](${href})`;
    const value = Editor.getValue();
    const next = (value.endsWith('\n') ? value : value + '\n') + link + '\n';
    Editor.setValue(next);
    onEditorChange(next);
    setTimeout(() => scrollEditorToEnd(), 60);
  }

  async function uploadSupplementaryFiles(files) {
    if (!state.currentId) return;
    const list = Array.from(files || []).filter((f) => f && f.size > 0);
    if (list.length === 0) return;
    if (!state.isEditing) {
      showBanner('Acquire a checkout to add files.', 'warn');
      return;
    }
    const filesToUpload = list.slice(0, 10);
    for (const file of filesToUpload) {
      try {
        const res = await Api.uploadSupplementary(state.currentId, file);
        const storedName = res && res.name;
        if (storedName) {
          appendSupplementaryLink(file.name, `supplementary/${storedName}`);
          showBanner('File added — the link was appended at the bottom of the document.', 'info');
        }
      } catch (err) {
        showBanner(`Upload failed: ${err.message}`, 'warn');
      }
    }
    if (filesToUpload.length < list.length) {
      showBanner(`Only the first ${filesToUpload.length} files were uploaded.`, 'warn');
    }
    await refreshSupplementaryList();
  }

  async function refreshSupplementaryList() {
    try {
      const res = await Api.listSupplementary(state.currentId);
      state.supplementary = (res && res.files) || [];
    } catch (_) {
      // fall back to the cached payload
    }
    renderSupplementary();
  }

  async function doDownload(format, includeSupplement) {
    if (!state.currentId) return;
    if (els.btnDownload) els.btnDownload.disabled = true;
    try {
      const res = await Api.download(state.currentId, format, { includeSupplement: !!includeSupplement });
      triggerBlobDownload(res.blob, res.filename || (format === 'html' ? `${state.currentId}.html` : `${state.currentId}.md`));
      const hasFiles = !!includeSupplement && (state.supplementary || []).length > 0;
      const note = format === 'md' || format === 'html'
        ? `${format === 'md' ? 'Markdown' : 'HTML'} downloaded (zip when the document has images or ${hasFiles ? 'supplementary files' : 'images'}).`
        : 'PDF downloaded.';
      if (els.downloadNote) els.downloadNote.textContent = note;
    } catch (err) {
      showBanner('Download failed: ' + err.message, 'warn');
    } finally {
      if (els.btnDownload) els.btnDownload.disabled = false;
    }
  }

  // Download the scratch version, then purge it. Used when the scratch is
  // stale or someone else holds the document.
  async function downloadScratchAndPurge() {
    if (!state.currentId) return;
    try {
      const res = await Api.downloadTemp(state.currentId);
      triggerBlobDownload(res.blob, res.filename || `temp-${state.currentId}.md`);
      await Api.purgeTemp(state.currentId);
      state.temp = false;
      state.tempUser = '';
      state.tempLastUpdatedAt = '';
      state.inScratch = false;
      showBanner('Temporary version downloaded and purged.', 'info');
      // re-render the committed document (editor may currently show scratch)
      await loadDocument(state.currentId);
    } catch (err) {
      showBanner('Temporary version download failed: ' + err.message, 'warn');
    }
  }

  if (els.btnDownload) {
    els.btnDownload.addEventListener('click', () => {
      const format = els.downloadFormat ? els.downloadFormat.value : 'md';
      const includeSupplement = !!(els.includeSupplement && els.includeSupplement.checked && (state.supplementary || []).length > 0);
      doDownload(format, includeSupplement);
    });
  }

  // Upload via file picker button
  if (els.addFileBtn && els.fileInput) {
    els.addFileBtn.addEventListener('click', () => els.fileInput.click());
    els.fileInput.addEventListener('change', () => {
      const files = Array.from(els.fileInput.files || []);
      els.fileInput.value = '';
      uploadSupplementaryFiles(files);
    });
  }

  // Drag-and-drop onto the document window
  const dropZone = els.viewerView;
  if (dropZone) {
    let dragCounter = 0;
    const show = () => { if (els.dropOverlay) els.dropOverlay.hidden = false; };
    const hide = () => { if (els.dropOverlay) els.dropOverlay.hidden = true; };
    dropZone.addEventListener('dragenter', (e) => {
      if (!e.dataTransfer) return;
      if (!Array.from(e.dataTransfer.types || []).includes('Files')) return;
      dragCounter++;
      show();
    });
    dropZone.addEventListener('dragover', (e) => {
      if (!e.dataTransfer) return;
      if (!Array.from(e.dataTransfer.types || []).includes('Files')) return;
      e.preventDefault();
    });
    dropZone.addEventListener('dragleave', (e) => {
      dragCounter = Math.max(0, dragCounter - 1);
      if (dragCounter === 0) hide();
    });
    dropZone.addEventListener('drop', (e) => {
      if (!e.dataTransfer) return;
      if (!Array.from(e.dataTransfer.types || []).includes('Files')) return;
      e.preventDefault();
      hide();
      dragCounter = 0;
      if (!state.isEditing) {
        showBanner('Acquire a checkout before adding files.', 'warn');
        return;
      }
      const files = Array.from(e.dataTransfer.files || []);
      uploadSupplementaryFiles(files);
    });
  }

  // ---------- force-unlock overlay ----------
  // Idle threshold (ms): considered "idle" after this much no-activity time.
  // Frontend-only (no config knob exists for this).
  const IDLE_THRESHOLD_MS = 30000;
  // Tracked state for idle/expiry detection.
  const FORCE_UNLOCK_COOLDOWN_MS = 60000;

  function hideForceUnlockOverlay() {
    clearExpiryTimer();
    if (!els.forceUnlockOverlay) return;
    els.forceUnlockOverlay.hidden = true;
    els.forceUnlockActions.innerHTML = '';
    forceUnlockMode = null;
  }

  function showForceUnlockOverlay({ eyebrow, title, text, buttons, dismissable = true }) {
    if (!els.forceUnlockOverlay) return;
    if (els.forceUnlockEyebrow) els.forceUnlockEyebrow.textContent = eyebrow || 'Checkout lost';
    els.forceUnlockTitle.textContent = title;
    els.forceUnlockText.textContent = text;
    els.forceUnlockActions.innerHTML = '';
    for (const btn of buttons || []) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'btn ' + (btn.primary ? 'btn-primary' : 'btn-outline');
      b.textContent = btn.label;
      b.addEventListener('click', (e) => {
        e.stopPropagation();
        btn.onClick();
      });
      els.forceUnlockActions.appendChild(b);
    }
    // The dismiss hint only makes sense for dismissable overlays.
    const hint = els.forceUnlockOverlay.querySelector('.force-unlock-dismiss');
    if (hint) hint.hidden = !dismissable;
    els.forceUnlockOverlay.dataset.dismissable = dismissable ? '1' : '0';
    els.forceUnlockOverlay.hidden = false;
  }

  function dismissForceUnlockOverlay(fallback) {
    const mode = forceUnlockMode;
    hideForceUnlockOverlay();
    forceUnlockMode = null;
    if (mode === 'idle') {
      // Keep editing: renew the checkout, scratch stays as-is. The expiry
      // timer is cancelled by hideForceUnlockOverlay(); set lastActivityAt
      // so the idle detector does not re-warn on the very next poll.
      state.idleWarned = true; // keep suppressed while the renewal is in flight
      state.lastActivityAt = Date.now();
      Api.confirmLock(state.currentId).then((res) => {
        const newExpiry = (res && res.expiresAt) || '';
        state.lockExpiresAt = newExpiry || state.lockExpiresAt || '';
        state.idleWarned = false;   // allow the next idle stretch to warn
        state.lastActivityAt = Date.now();
        renderActivity();
      }).catch((err) => {
        state.idleWarned = false;   // renew failed — let the warning re-appear
        showBanner('Could not renew checkout: ' + err.message, 'warn');
      });
    }
    if (fallback) fallback();
  }

  let forceUnlockMode = null; // 'idle' | 'expired'
  let expiryTimer = null;

  function clearExpiryTimer() {
    if (expiryTimer) { clearTimeout(expiryTimer); expiryTimer = null; }
  }

  // Idle-warning overlay: about to be force-unlocked because idle.
  // Enter/click resumes the session by renewing the checkout.
  function showIdleWarningOverlay() {
    forceUnlockMode = 'idle';
    showForceUnlockOverlay({
      title: 'You are about to be forcefully unlocked',
      eyebrow: 'About to expire',
      text: 'Your checkout is about to expire because you appear to be idle. Press Enter or click anywhere to keep editing — your temporary version is saved.',
      buttons: [{
        label: 'Keep editing (renew checkout)',
        primary: true,
        onClick: () => dismissForceUnlockOverlay(),
      }],
    });
    // Auto-expire: if the user doesn't dismiss in time, hide the warning
    // the moment the lock lapses and surface the expired state.
    clearExpiryTimer();
    const expires = new Date(state.lockExpiresAt);
    if (state.lockExpiresAt && !isNaN(expires.getTime())) {
      const remaining = expires.getTime() - Date.now();
      if (remaining > 0) {
        expiryTimer = setTimeout(() => {
          expiryTimer = null;
          if (forceUnlockMode !== 'idle') return; // already dismissed/renewed
          hideForceUnlockOverlay();
          state.lockedBy = '';
          applyLockUI('');
          saveScratch().catch(() => {});
          showExpiredOverlay();
        }, remaining + 250);
      }
    }
  }

  // Expired overlay: checkout was force-unlocked (idle expiry or admin force).
  function showExpiredOverlay() {
    if (state.editingLost) return; // already surfaced
    state.editingLost = true;
    forceUnlockMode = 'expired';
    const me = currentUserName();
    const meta = scratchMeta();
    const otherLocked = someoneElseLocked();
    const buttons = [];
    let text;
    if (meta.scratchMine) {
      // Scratch exists — honor the metadata ages + lock state.
      if (!otherLocked && meta.scratchNewer) {
        // Nobody re-checked-out and the scratch is newer: resume editing.
        text = 'Your changes were saved to the temporary version. Nobody else has updated the document — you can check out and continue editing.';
        buttons.push({
          label: 'Resume editing',
          primary: true,
          onClick: () => {
            hideForceUnlockOverlay();
            resumeEditing();
          },
        });
      } else {
        // Someone else checked out (or the scratch is stale): keep my changes.
        text = 'Your changes were saved to the temporary version. ' + (otherLocked
          ? 'Someone else has the document checked out — download a markdown copy of your changes. They will be purged after download.'
          : 'Your temporary version is older than the committed document — download a markdown copy of your changes. They will be purged after download.');
        buttons.push({
          label: 'Download my changes & purge temporary',
          primary: true,
          onClick: async () => {
            hideForceUnlockOverlay();
            await downloadScratchAndPurge();
          },
        });
      }
    } else {
      // No scratch to keep — fall back to the committed document.
      text = 'Your changes were saved to the temporary version. ' + (otherLocked
        ? 'The document was updated by someone else while you were away.'
        : 'No one else has updated the document.');
      buttons.push({
        label: otherLocked ? 'Download current document' : 'Resume editing',
        primary: true,
        onClick: () => {
          hideForceUnlockOverlay();
          if (otherLocked) doDownload('md');
          else resumeEditing();
        },
      });
    }
    buttons.push({
      label: 'View current document',
      primary: false,
      onClick: () => hideForceUnlockOverlay(),
    });
    showForceUnlockOverlay({
      eyebrow: 'Checkout lost',
      title: 'You have been forcefully unlocked',
      text,
      buttons,
    });
  }

  // Resume editing after a force-unlock: re-acquire the checkout and load
  // the scratch version.
  async function resumeEditing() {
    if (!state.currentId) return;
    try {
      await Api.acquireLock(state.currentId);
    } catch (err) {
      showBanner('Could not resume editing: ' + err.message, 'warn');
      await loadDocument(state.currentId);
      return;
    }
    state.lockedBy = currentUserName();
    state.sessionAt = Date.now();
    state.sessionUpdatedAt = state.updatedAt;
    state.editingLost = false;
    state.idleWarned = false;
    // load the scratch version back into the editor
    let scratch = '';
    try {
      const t = await Api.getTemp(state.currentId);
      if (t && typeof t.content === 'string') scratch = t.content;
    } catch (_) {}
    if (scratch !== '') {
      state.body = scratch;
      state.inScratch = true;
    } else {
      state.body = (await Api.getDocument(state.currentId)).body || '';
      state.inScratch = false;
    }
    state.savedBody = state.body;
    state.dirty = false;
    Editor.setValue(state.body);
    renderMineUI();
    showBanner('Checkout renewed — resumed editing.', 'info');
  }

  // Overlay dismiss: Enter or click anywhere outside the card. Overlays
  // that are explicitly non-dismissable (e.g. the temporary-version prompt)
  // ignore both — the user must take an action on the buttons.
  function overlayDismissible() {
    return !!els.forceUnlockOverlay && els.forceUnlockOverlay.dataset.dismissable !== '0';
  }
  if (els.forceUnlockOverlay) {
    els.forceUnlockOverlay.addEventListener('click', (e) => {
      if (!overlayDismissible()) return;
      // Clicking anywhere on the overlay dismisses it (action buttons stop
      // propagation and handle their own action).
      dismissForceUnlockOverlay();
    });
    document.addEventListener('keydown', (e) => {
      if (e.key !== 'Enter') return;
      if (els.forceUnlockOverlay && !els.forceUnlockOverlay.hidden && overlayDismissible() && !(e.target instanceof HTMLButtonElement)) {
        e.preventDefault();
        dismissForceUnlockOverlay();
      }
    });
  }

  // Idle-warning + force-unlock detection from the polling loop.
  function detectForceState() {
    if (!state.isEditing || state.viewingHistorical) return;
    const me = currentUserName();
    const lockHeldByMe = state.lockedBy && me && state.lockedBy.toLowerCase() === me.toLowerCase();
    const lockGone = !lockHeldByMe && !!state.sessionAt; // was editing, now not
    if (lockGone) {
      // best-effort: make sure the scratch is saved before surfacing
      saveScratch().catch(() => {});
      showExpiredOverlay();
      return;
    }
    // idle warning: lock expiring within the configured confirm window while
    // we still hold it and the user looks idle. The idle threshold (30s) is a
    // documented frontend constant — no config knob exists for it.
    if (!state.idleWarned && state.lockExpiresAt) {
      const expires = new Date(state.lockExpiresAt);
      if (!isNaN(expires)) {
        const ms = expires.getTime() - Date.now();
        const last = state.lastActivityAt || 0;
        const idleMs = last ? Date.now() - last : 0;
        if (ms > 0 && ms < state.confirmWindowMs && idleMs > IDLE_THRESHOLD_MS) {
          state.idleWarned = true;
          showIdleWarningOverlay();
        }
      }
    }
  }

  // track user activity (typing, clicks) so idle detection is honest
  document.addEventListener('keydown', () => {
    if (state.isEditing && !state.viewingHistorical) state.lastActivityAt = Date.now();
  }, { passive: true });
  document.addEventListener('pointerdown', () => {
    if (state.isEditing && !state.viewingHistorical) state.lastActivityAt = Date.now();
  }, { passive: true });

  // ---------- wire lock buttons ----------
  els.btnLock.addEventListener('click', acquireLock);
  els.btnUnlock.addEventListener('click', releaseLock);

  if (els.btnBackCurrent) {
    els.btnBackCurrent.addEventListener('click', backToCurrent);
  }

  if (els.btnForceUnlock) {
    els.btnForceUnlock.addEventListener('click', forceUnlock);
  }

  async function forceUnlock() {
    if (!state.currentId) return;
    els.btnForceUnlock.disabled = true;
    try {
      await Api.forceUnlock(state.currentId);
      state.isEditing = false;
      showBanner('Checkout force-released.', 'info');
      await refreshDocument();
    } catch (err) {
      showBanner('Force unlock failed: ' + err.message, 'warn');
    } finally {
      els.btnForceUnlock.disabled = false;
    }
  }

  window.onUserChanged = () => {
    if (!state.currentId) return;
    // Reset stale editing state: the previous user's checkout is gone from
    // the frontend's perspective. Backend lock state (if any) is re-read.
    state.isEditing = false;
    cancelReleaseArm();
    hideForceUnlockOverlay();
    state.editingLost = false;
    state.sessionAt = null;
    state.sessionUpdatedAt = null;
    state.lastActivityAt = null;
    state.idleWarned = false;
    state.viewingHistorical = null;
    hideHistoricalBanner();
    document.querySelectorAll('.history-item.is-viewing').forEach((el) => el.classList.remove('is-viewing'));
    setScratch('', '');
    loadDocument(state.currentId);
  };

  // Periodically refresh lock/activity state so others see temp activity.
  let refreshTimer = null;
  function startPolling() {
    stopPolling();
    refreshTimer = setInterval(() => {
      if (!state.currentId || document.hidden) return;
      if (state.viewingHistorical) return;
      refreshDocument().catch(() => {});
    }, 8000);
  }
  function stopPolling() {
    if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null; }
  }

  // Flush the scratch version on navigation/close (best-effort).
  window.addEventListener('beforeunload', () => {
    if (!state.currentId || !state.isEditing) return;
    if (!state.dirty && state.body === state.savedBody) return;
    try {
      // Identity header is required (the API rejects headerless mutations);
      // attribution is derived server-side from the claims.
      const me = window.UserSwitcher && window.UserSwitcher.currentUser ? window.UserSwitcher.currentUser() : '';
      fetch(`/api/documents/${encodeURIComponent(state.currentId)}/temp`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'X-Dev-User': me || '' },
        body: JSON.stringify({ content: state.body }),
        keepalive: true,
      });
    } catch (_) {}
  });

  async function refreshDocument() {
    if (!state.currentId) return;
    try {
      const doc = await Api.getDocument(state.currentId);
      state.lockedBy = doc.lockedBy || '';
      state.isLockedByOther = !!doc.lockedBy;
      state.temp = !!doc.temp;
      state.tempUser = doc.tempUser || '';
      state.tempLastUpdatedAt = doc.tempLastUpdatedAt || '';
      state.lockExpiresAt = doc.lockExpiresAt || '';
      state.createdAt = doc.createdAt || state.createdAt;
      state.updatedAt = doc.updatedAt || state.updatedAt;
      state.by = doc.updatedBy || state.by;
      els.metaCreated.textContent = state.createdAt ? formatDate(state.createdAt) : '—';
      els.metaUpdated.textContent = state.updatedAt ? formatDate(state.updatedAt) : '—';
      els.metaBy.textContent = state.by || '—';
      // keep body in sync only if the user isn't actively typing
      if (!state.isEditing && !state.viewingHistorical) {
        state.body = doc.body;
        if (!els.editorRoot.contains(document.activeElement)) {
          Editor.setValue(doc.body);
        }
      }
      applyLockUI(doc.lockedBy || '');
      detectForceState();
    } catch (_) {}
  }

  // ---------- wire tags ----------
  els.tagInput.addEventListener('focus', () => {
    tagSuggestionsVisible = true;
    renderTagSuggestions();
  });
  els.tagInput.addEventListener('input', () => {
    tagSuggestActive = -1;
    tagSuggestionsVisible = true;
    renderTagSuggestions();
  });
  els.tagInput.addEventListener('keydown', (e) => {
    if (!state.isEditing) return;
    if (e.key === ' ') {
      // space locks in the current input as a pending tag
      e.preventDefault();
      lockInPending(els.tagInput.value);
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      if (tagSuggestActive >= 0) {
        const item = els.tagSuggest.querySelectorAll('.tag-suggest-item')[tagSuggestActive];
        if (item) { lockInPending(item.textContent); return; }
      }
      commitPendingTags();
      return;
    }
    if (e.key === 'Tab') {
      e.preventDefault();
      commitPendingTags();
      return;
    }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const n = els.tagSuggest.querySelectorAll('.tag-suggest-item').length;
      if (n === 0) return;
      tagSuggestActive = e.key === 'ArrowDown'
        ? Math.min(tagSuggestActive + 1, n - 1)
        : (tagSuggestActive <= 0 ? -1 : tagSuggestActive - 1);
      renderTagSuggestions();
      return;
    }
    if (e.key === 'Escape') {
      els.tagInput.value = '';
      tagSuggestionsVisible = false;
      renderTagSuggestions();
      return;
    }
  });
  // hide the dropdown on blur; keep it briefly so suggestion clicks land
  els.tagInput.addEventListener('blur', () => {
    setTimeout(() => {
      tagSuggestionsVisible = false;
      renderTagSuggestions();
    }, 130);
  });
  els.tagAdd.addEventListener('click', () => { if (state.isEditing) commitPendingTags(); });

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
      if (releaseArmed) cancelReleaseArm();
      if (state.viewingHistorical) backToCurrent();
      if (!els.btnDeleteConfirm.hidden) {
        els.btnDeleteConfirm.hidden = true;
        els.btnDelete.hidden = false;
      }
    }
  });

  // ---------- init ----------
  function initApp() {
    if (isNew) {
      initNewMode();
      return;
    }
    if (docId) {
      // Load server-side lock configuration (TTL + confirm-prompt window).
      // Best-effort: fall back to the built-in 30s window on failure.
      Api.getLockConfig()
        .then((cfg) => {
          if (cfg && typeof cfg.confirmWindowSeconds === 'number' && cfg.confirmWindowSeconds > 0) {
            state.confirmWindowMs = cfg.confirmWindowSeconds * 1000;
          }
        })
        .catch(() => {})
        .finally(() => {
          loadDocument(docId).then(() => startPolling());
          window.addEventListener('beforeunload', stopPolling);
        });
      return;
    }
    showBanner('No document specified.', 'warn');
    history.replaceState({}, '', '/');
    setTimeout(() => { location.href = '/'; }, 1200);
  }

  // ---- mobile sidebar drawer (hamburger) ----
  function setSidebarOpen(open) {
    document.body.classList.toggle('sidebar-open', open);
    if (els.sidebarScrim) els.sidebarScrim.hidden = !open;
    if (els.sidebarToggle) els.sidebarToggle.setAttribute('aria-expanded', open ? 'true' : 'false');
  }
  if (els.sidebarToggle) {
    els.sidebarToggle.addEventListener('click', () => {
      setSidebarOpen(!document.body.classList.contains('sidebar-open'));
    });
  }
  if (els.sidebarScrim) {
    els.sidebarScrim.addEventListener('click', () => setSidebarOpen(false));
  }
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && document.body.classList.contains('sidebar-open')) setSidebarOpen(false);
  });

  if (typeof window.UserSwitcher !== 'undefined') {
    window.UserSwitcher.load().then(initApp).catch(initApp);
  } else {
    initApp();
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
    syncSidebarControls();
  };
})();
