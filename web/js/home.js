// Homepage — document selection with filter/search, recently-worked-on
// section, and a collapsible tag browser. No editing happens here.
(function () {
  'use strict';

  const $ = (sel) => document.querySelector(sel);

  const els = {
    docList: $('#doc-list'),
    docCount: $('#doc-count'),
    headTitle: $('#home-head-title'),
    filterNote: $('#filter-note'),
    filterQ: $('#filter-q'),
    showDeletedBtn: $('#btn-show-deleted'),
    banner: $('#home-banner'),
    recentSection: $('#recent-section'),
    recentList: $('#recent-list'),
    tagSection: $('#tag-section'),
    tagSectionCount: $('#tag-section-count'),
    tagFilterInput: $('#tag-filter-input'),
    tagCloud: $('#tag-cloud'),
    pagerInfo: $('#pager-info'),
    pagerSize: $('#pager-size'),
    pagerPrev: $('#pager-prev'),
    pagerNext: $('#pager-next'),
  };

  let filterTimer = null;
  let cachedAllDocs = null;  // last unfiltered list (drives cloud + recent)
  let showDeleted = false;  // admin-only: list deleted documents instead

  // pagination — the page size persists per user; the current page resets
  // (to 0) whenever the filters or the page size change.
  const PAGE_SIZE_KEY = 'mdk-page-size';
  const PAGE_SIZE_OPTIONS = [10, 25, 50, 100];
  let pageSize = (() => {
    try {
      const v = parseInt(localStorage.getItem(PAGE_SIZE_KEY) || '', 10);
      if (PAGE_SIZE_OPTIONS.includes(v)) return v;
    } catch (_) {}
    return 10;
  })();
  let page = 0;

  // selected tags (synced to the URL query string)
  const url = new URL(window.location.href);
  let selectedTags = url.searchParams.getAll('tag').map((t) => t.trim()).filter(Boolean);

  function showBanner(msg, kind) {
    els.banner.hidden = false;
    els.banner.className = 'global-banner' + (kind === 'info' ? ' info' : kind === 'warn' ? ' warn' : '');
    els.banner.textContent = msg;
    setTimeout(() => { els.banner.hidden = true; }, 8000);
  }

  function currentFilters() {
    const f = {
      q: els.filterQ.value.trim(),
      tags: selectedTags.slice(),
    };
    if (showDeleted) f.deleted = true;
    return f;
  }

  function hasFilters() {
    const f = currentFilters();
    return !!(f.q || f.tags.length);
  }

  // --- URL sync (bookmarkable tag filter) ---
  function syncUrl() {
    const u = new URL(window.location.href);
    u.searchParams.delete('tag');
    for (const t of selectedTags) u.searchParams.append('tag', t);
    history.replaceState({}, '', u.pathname + (u.search ? '?' + u.searchParams.toString() : '') + u.hash);
  }

  function isSelected(tag) {
    return selectedTags.some((t) => t.toLowerCase() === (tag || '').toLowerCase());
  }

  function toggleTag(tag) {
    tag = (tag || '').trim();
    if (!tag) return;
    if (isSelected(tag)) {
      selectedTags = selectedTags.filter((t) => t.toLowerCase() !== tag.toLowerCase());
    } else {
      selectedTags.push(tag);
    }
    syncUrl();
    load();
  }

  // --- wildcard matcher (* = any characters, case-insensitive) ---
  function escapeRegExp(s) {
    return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }
  function wildcardMatch(pattern, text) {
    const p = (pattern || '').trim().toLowerCase();
    if (!p) return true;
    const regex = p.split('*').map(escapeRegExp).join('.*');
    return new RegExp(regex).test((text || '').toLowerCase());
  }

  function fmtDate(iso) {
    if (!iso) return '';
    const d = new Date(iso);
    if (isNaN(d)) return '';
    const now = Date.now();
    const diff = now - d.getTime();
    if (diff < 60 * 1000) return 'just now';
    if (diff < 60 * 60 * 1000) return `${Math.floor(diff / 60000)} min ago`;
    if (diff < 24 * 60 * 60 * 1000) return `${Math.floor(diff / 3600000)} hr ago`;
    if (diff < 7 * 24 * 60 * 60 * 1000) return `${Math.floor(diff / 86400000)} d ago`;
    return d.toLocaleDateString();
  }

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  // The template prefix (frozen at creation time) is always shown in front of
  // the description, e.g. "System Process: new user onboarding".
  function displayDescription(doc) {
    const desc = (doc && typeof doc.description === 'string') ? doc.description.trim() : '';
    if (!desc) return '';
    const prefix = (doc && typeof doc.templatePrefix === 'string') ? doc.templatePrefix.trim() : '';
    return prefix ? `${prefix}: ${desc}` : desc;
  }

  // Template avatar/accent colour — resolved server-side by looking the
  // document's template ID up in the template's sidecar metadata.
  function templateColor(doc) {
    return (doc && typeof doc.templateColor === 'string' && /^#[0-9a-fA-F]{6}$/.test(doc.templateColor))
      ? doc.templateColor : '';
  }

  // --- recently-worked-on section ---
  function renderRecent(allDocs) {
    const section = els.recentSection;
    const list = els.recentList;
    const existingIds = allDocs.map((d) => d.id);
    const recent = window.RecentDocs ? window.RecentDocs.prune(existingIds) : [];
    if (!recent.length) {
      section.hidden = true;
      list.innerHTML = '';
      return;
    }
    const byId = new Map(allDocs.map((d) => [d.id, d]));
    list.innerHTML = '';
    for (const entry of recent.slice(0, 6)) {
      const doc = byId.get(entry.id);
      const a = el('a', 'recent-card');
      a.href = `/document.html?id=${encodeURIComponent(entry.id)}`;
      const thumb = el('span', 'recent-thumb', (entry.title || entry.id || '?').trim()[0].toUpperCase());
      thumb.setAttribute('aria-hidden', 'true');
      const tColor = templateColor(doc);
      if (tColor) thumb.style.background = tColor;
      const meta = el('span', 'recent-meta');
      const title = el('span', 'recent-title', doc ? (doc.title || doc.id) : (entry.title || entry.id));
      title.title = entry.title || entry.id;
      const when = el('span', 'recent-date');
      const updatedAt = (doc && doc.updatedAt) || entry.updatedAt;
      if (updatedAt) {
        when.textContent = `Edited ${fmtDate(updatedAt)}`;
      }
      meta.appendChild(title);
      if (when.textContent) meta.appendChild(when);
      a.appendChild(thumb);
      a.appendChild(meta);

      // hover preview: larger thumbnail + title, tags, full timestamp
      const preview = el('span', 'recent-preview');
      preview.setAttribute('aria-hidden', 'true');
      const previewThumb = el('span', 'recent-preview-thumb', (entry.title || entry.id || '?').trim()[0].toUpperCase());
      if (tColor) previewThumb.style.background = tColor;
      const previewBody = el('span', 'recent-preview-body');
      previewBody.appendChild(el('span', 'recent-preview-title', doc ? (doc.title || doc.id) : (entry.title || entry.id)));
      const rDesc = displayDescription(doc);
      if (rDesc) {
        previewBody.appendChild(el('span', 'recent-preview-snippet', rDesc));
      }
      const docTags = (doc && doc.tags) || [];
      if (docTags.length) {
        const tagsWrap = el('span', 'recent-preview-tags');
        for (const t of docTags) tagsWrap.appendChild(el('span', 'tag-chip tag-chip-sm', t));
        previewBody.appendChild(tagsWrap);
      }
      if (updatedAt) {
        const d = new Date(updatedAt);
        const ts = !isNaN(d) ? d.toLocaleString() : updatedAt;
        previewBody.appendChild(el('span', 'recent-preview-when', `Edited ${ts}`));
      }
      preview.appendChild(previewThumb);
      preview.appendChild(previewBody);
      a.appendChild(preview);
      list.appendChild(a);
    }
    section.hidden = false;
  }

  // --- tag cloud ---
  function renderTagCloud(allDocs) {
    const counts = new Map();
    for (const doc of allDocs) {
      for (const tag of (doc.tags || [])) {
        counts.set(tag, (counts.get(tag) || 0) + 1);
      }
    }
    const pattern = els.tagFilterInput ? els.tagFilterInput.value.trim() : '';
    const shown = [...counts.entries()]
      .filter(([tag]) => wildcardMatch(pattern, tag))
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));

    els.tagSectionCount.textContent = counts.size ? `(${counts.size})` : '';
    els.tagCloud.innerHTML = '';
    if (!shown.length) {
      els.tagCloud.appendChild(el('span', 'tag-cloud-empty', pattern ? `No tags match “${pattern}”.` : 'No tags yet — add tags while editing.'));
      return;
    }
    for (const [tag, count] of shown) {
      const btn = el('button', 'tag-cloud-item');
      btn.type = 'button';
      btn.textContent = `${tag} ×${count}`;
      const active = isSelected(tag);
      if (active) btn.classList.add('is-active');
      btn.setAttribute('aria-pressed', String(active));
      btn.addEventListener('click', () => {
        toggleTag(tag);
      });
      els.tagCloud.appendChild(btn);
    }
  }

  // --- documents list ---
  function renderPager(total, totalPages) {
    const info = els.pagerInfo;
    const prev = els.pagerPrev;
    const next = els.pagerNext;
    const size = els.pagerSize;
    if (!info) return;
    if (size) size.value = String(pageSize);
    if (total === 0) {
      info.textContent = '';
      if (prev) prev.disabled = true;
      if (next) next.disabled = true;
      return;
    }
    const from = page * pageSize + 1;
    const to = Math.min((page + 1) * pageSize, total);
    info.textContent = `Page ${page + 1} of ${totalPages} · ${from}–${to} of ${total}`;
    if (prev) prev.disabled = page <= 0;
    if (next) next.disabled = page >= totalPages - 1;
  }

  function renderList(docs) {
    const total = docs.length;
    const totalPages = Math.max(1, Math.ceil(total / pageSize));
    if (page >= totalPages) page = totalPages - 1;
    const start = page * pageSize;
    const pageDocs = docs.slice(start, start + pageSize);
    if (els.docCount) els.docCount.textContent = total ? `(${total})` : '';
    renderDocList(pageDocs);
    renderPager(total, totalPages);
  }

  function renderDocList(docs) {
    els.filterNote.hidden = !hasFilters();
    els.docList.innerHTML = '';

    if (docs.length === 0) {
      const li = document.createElement('li');
      li.className = 'empty';
      li.textContent = hasFilters()
        ? (showDeleted ? 'No deleted documents match the current filters.' : 'No documents match the current filters.')
        : (showDeleted ? 'No deleted documents.' : 'No documents yet — create one to get started.');
      els.docList.appendChild(li);
      return;
    }

    for (const doc of docs) {
      const li = document.createElement('li');
      const a = document.createElement('a');
      a.className = 'doc-card';
      a.href = `/document.html?id=${encodeURIComponent(doc.id)}`;
      if (doc.lockedBy) a.classList.add('locked-other');
      // Template accent: a thick left border in the template's colour.
      const dColor = templateColor(doc);
      if (dColor) {
        a.classList.add('doc-card-accent');
        a.style.borderLeftColor = dColor;
      }

      const title = document.createElement('span');
      title.className = 'doc-title';
      title.textContent = doc.title || doc.id;

      const descText = displayDescription(doc);
      const desc = descText ? document.createElement('span') : null;
      if (desc) {
        desc.className = 'doc-desc';
        desc.textContent = descText;
      }

      const idLine = document.createElement('span');
      idLine.className = 'doc-id';
      idLine.textContent = doc.id;

      const meta = document.createElement('span');
      meta.className = 'doc-meta';
      const bits = [];
      if (doc.updatedBy) bits.push(doc.updatedBy);
      if (doc.updatedAt) {
        const d = new Date(doc.updatedAt);
        if (!isNaN(d)) bits.push(d.toLocaleDateString());
      }
      if (doc.lockedBy) bits.push('locked');
      if (showDeleted) bits.push('deleted');
      meta.textContent = bits.join(' · ');

      if (doc.tags && doc.tags.length) {
        const tagRow = document.createElement('span');
        tagRow.className = 'doc-tags';
        for (const tag of doc.tags) {
          const s = document.createElement('span');
          s.className = 'tag-chip tag-chip-sm';
          s.role = 'button';
          s.tabIndex = 0;
          s.textContent = tag;
          s.title = `Filter by “${tag}”`;
          s.setAttribute('aria-pressed', String(isSelected(tag)));
          if (isSelected(tag)) s.classList.add('is-active');
          s.addEventListener('click', (evt) => {
            evt.preventDefault();
            evt.stopPropagation();
            toggleTag(tag);
          });
          s.addEventListener('keydown', (evt) => {
            if (evt.key === 'Enter' || evt.key === ' ') {
              evt.preventDefault();
              evt.stopPropagation();
              toggleTag(tag);
            }
          });
          tagRow.appendChild(s);
        }
        a.appendChild(tagRow);
      }

      a.appendChild(title);
      if (desc) a.appendChild(desc);
      a.appendChild(idLine);
      a.appendChild(meta);
      li.appendChild(a);
      els.docList.appendChild(li);
    }
  }

  // Monotonic request id: rapid filter typing fires overlapping loads; only
  // the newest one may render, so stale responses are dropped.
  let loadSeq = 0;

  async function load() {
    const seq = ++loadSeq;
    // unfiltered list: drives the tag cloud and the prune — for the deleted
    // view it covers the deleted set only; the recent section always uses
    // the regular library and is not affected by the toggle.
    let allDocs = cachedAllDocs || [];
    try {
      const res = await Api.listDocuments(showDeleted ? { deleted: true } : {});
      if (seq !== loadSeq) return; // superseded by a newer load
      allDocs = res.documents || [];
      cachedAllDocs = allDocs;
    } catch (err) {
      if (seq !== loadSeq) return;
      showBanner('Failed to load documents: ' + err.message);
      // still try the filtered list so the page isn't blank
      allDocs = cachedAllDocs || [];
    }

    const regular = showDeleted ? await fetchRegularDocs() : allDocs;
    if (seq !== loadSeq) return;
    renderRecent(regular);
    renderTagCloud(allDocs);

    // filtered list (q + selected tag) — paginated
    try {
      const res = await Api.listDocuments(currentFilters());
      if (seq !== loadSeq) return;
      renderList(res.documents || []);
    } catch (err) {
      if (seq !== loadSeq) return;
      els.docList.innerHTML = '';
      const li = document.createElement('li');
      li.className = 'empty';
      li.textContent = 'Failed to load documents.';
      els.docList.appendChild(li);
      showBanner('Failed to load documents: ' + err.message);
    }
  }

  // The Recently worked on section always shows live documents, regardless of
  // the deleted toggle (it is not part of the filtered view).
  async function fetchRegularDocs() {
    try {
      const res = await Api.listDocuments({});
      return res.documents || [];
    } catch (_) {
      return [];
    }
  }

  function scheduleLoad() {
    page = 0;
    clearTimeout(filterTimer);
    filterTimer = setTimeout(load, 200);
  }
  function scheduleCloudOnly() {
    // wildcard input only re-renders the cloud — no list fetch needed
    clearTimeout(filterTimer);
    filterTimer = setTimeout(() => {
      if (cachedAllDocs) renderTagCloud(cachedAllDocs);
    }, 150);
  }

  ['input', 'change'].forEach((evt) => {
    els.filterQ.addEventListener(evt, scheduleLoad);
  });
  if (els.tagFilterInput) {
    els.tagFilterInput.addEventListener('input', scheduleCloudOnly);
  }

  function applyDeletedToggle() {
    const btn = els.showDeletedBtn;
    if (!btn) return;
    const role = window.UserSwitcher && typeof window.UserSwitcher.currentRole === 'function'
      ? window.UserSwitcher.currentRole()
      : null;
    const isAdmin = role === 'admin';
    btn.hidden = !isAdmin;
    if (!isAdmin && showDeleted) {
      showDeleted = false;
      btn.setAttribute('aria-pressed', 'false');
      btn.textContent = 'Show deleted';
    }
    if (isAdmin) {
      btn.textContent = showDeleted ? 'Show live' : 'Show deleted';
      btn.setAttribute('aria-pressed', String(showDeleted));
    }
    if (els.headTitle) els.headTitle.textContent = showDeleted ? 'Deleted documents' : 'Documents';
  }

  if (els.pagerPrev) {
    els.pagerPrev.addEventListener('click', () => {
      if (page > 0) { page -= 1; load(); }
    });
  }
  if (els.pagerNext) {
    els.pagerNext.addEventListener('click', () => {
      page += 1;
      load();
    });
  }
  if (els.pagerSize) {
    els.pagerSize.addEventListener('change', () => {
      const v = parseInt(els.pagerSize.value, 10);
      if (!PAGE_SIZE_OPTIONS.includes(v)) return;
      pageSize = v;
      page = 0;
      try { localStorage.setItem(PAGE_SIZE_KEY, String(v)); } catch (_) {}
      load();
    });
  }

  if (els.showDeletedBtn) {
    els.showDeletedBtn.addEventListener('click', () => {
      showDeleted = !showDeleted;
      if (showDeleted && selectedTags.length) {
        // keep tags — they behave in the same way, just over the deleted set
      }
      applyDeletedToggle();
      load();
    });
  }

  window.onUserChanged = () => {
    applyDeletedToggle();
    load();
  };

  UserSwitcher.load().then(() => {
    applyDeletedToggle();
    syncUrl();
    load();
  });
})();
