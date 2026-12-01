// Homepage — document selection with filter/search. No editing happens here.
// Clicking a document navigates to its editing page; "New document" opens
// the document page in creation mode.
(function () {
  'use strict';

  const $ = (sel) => document.querySelector(sel);

  const els = {
    docList: $('#doc-list'),
    docCount: $('#doc-count'),
    filterNote: $('#filter-note'),
    filterQ: $('#filter-q'),
    filterStatus: $('#filter-status'),
    filterTag: $('#filter-tag'),
    banner: $('#home-banner'),
  };

  let filterTimer = null;

  function showBanner(msg, kind) {
    els.banner.hidden = false;
    els.banner.className = 'global-banner' + (kind === 'info' ? ' info' : kind === 'warn' ? ' warn' : '');
    els.banner.textContent = msg;
    setTimeout(() => { els.banner.hidden = true; }, 8000);
  }

  function currentFilters() {
    return {
      q: els.filterQ.value.trim(),
      status: els.filterStatus.value,
      tag: els.filterTag.value.trim(),
    };
  }

  function hasFilters() {
    const f = currentFilters();
    return !!(f.q || f.status || f.tag);
  }

  async function load() {
    try {
      const filters = currentFilters();
      const res = await Api.listDocuments(filters);
      const docs = res.documents || [];

      els.docCount.textContent = docs.length ? `(${docs.length})` : '';
      els.filterNote.hidden = !hasFilters();
      els.docList.innerHTML = '';

      if (docs.length === 0) {
        const li = document.createElement('li');
        li.className = 'empty';
        li.textContent = hasFilters()
          ? 'No documents match the current filters.'
          : 'No documents yet — create one to get started.';
        els.docList.appendChild(li);
        return;
      }

      for (const doc of docs) {
        const li = document.createElement('li');
        const a = document.createElement('a');
        a.className = 'doc-card';
        a.href = `/document.html?id=${encodeURIComponent(doc.id)}`;
        if (doc.lockedBy) a.classList.add('locked-other');

        const title = document.createElement('span');
        title.className = 'doc-title';
        title.textContent = doc.title || doc.id;

        const idLine = document.createElement('span');
        idLine.className = 'doc-id';
        idLine.textContent = doc.id;

        const meta = document.createElement('span');
        meta.className = 'doc-meta';
        const bits = [];
        if (doc.status) bits.push(doc.status === 'published' ? 'Published' : 'Draft');
        if (doc.updatedBy) bits.push(doc.updatedBy);
        if (doc.updatedAt) {
          const d = new Date(doc.updatedAt);
          if (!isNaN(d)) bits.push(d.toLocaleDateString());
        }
        if (doc.lockedBy) bits.push('locked');
        meta.textContent = bits.join(' · ');

        const tags = (doc.tags || []).map((t) => document.createElement('span'));
        if (tags.length) {
          const tagRow = document.createElement('span');
          tagRow.className = 'doc-tags';
          for (const tag of doc.tags) {
            const s = document.createElement('span');
            s.className = 'tag-chip tag-chip-sm';
            s.textContent = tag;
            tagRow.appendChild(s);
          }
          a.appendChild(tagRow);
        }

        a.appendChild(title);
        a.appendChild(idLine);
        a.appendChild(meta);
        li.appendChild(a);
        els.docList.appendChild(li);
      }
    } catch (err) {
      els.docList.innerHTML = '';
      const li = document.createElement('li');
      li.className = 'empty';
      li.textContent = 'Failed to load documents.';
      els.docList.appendChild(li);
      showBanner('Failed to load documents: ' + err.message);
    }
  }

  function scheduleLoad() {
    clearTimeout(filterTimer);
    filterTimer = setTimeout(load, 200);
  }

  ['input', 'change'].forEach((evt) => {
    els.filterQ.addEventListener(evt, scheduleLoad);
    els.filterTag.addEventListener(evt, scheduleLoad);
    els.filterStatus.addEventListener(evt, scheduleLoad);
  });

  UserSwitcher.load().then(() => load());
})();
