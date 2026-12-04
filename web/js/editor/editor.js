// TOAST UI Editor wrapper (spec §2.2). Owns the editor lifecycle, the image-upload
// flow, and the markdown/image-ref mapping. UI elements (prompts/banners) are
// page-local — no browser popups (alert/prompt/confirm) are used anywhere.
//
// Public API (window.Editor):
//   Editor.init({ container, docId, onChange, onError, onImagePromptShow,
//                 onImagePromptHide, onImageError })
//   Editor.ready
//   Editor.getValue()          — canonical markdown (images/<id>.<ext>)
//   Editor.setValue(text)      — canonical markdown
//   Editor.setReadOnly(bool)
//   Editor.destroy()
//   Editor.submitImageDescription(description) — from the inline form
//   Editor.cancelImagePrompt()

const Editor = (() => {
  let instance = null;        // the Toast instance (editable editor or viewer)
  let host = null;            // host element
  let isViewer = false;       // true when `instance` is a read-only viewer
  let allowImages = true;     // image uploads (document-only)
  let currentDocId = null;
  let currentBody = '';       // canonical markdown currently shown

  let onChangeCb = null;
  let onErrorCb = null;
  let onImagePromptShowCb = null;
  let onImagePromptHideCb = null;
  let onImageErrorCb = null;

  // Pending upload state
  let pendingFile = null;
  let pendingCallback = null;
  let changeSuppressed = false;

  // imageId -> file extension, learned from the canonical markdown (images/<id>.<ext>)
  const imageExtById = new Map();

  let resizeBound = false;

  function currentFrameHeight() {
    const frame = host ? host.parentElement : null;
    if (!frame) return 500;
    const h = Math.floor(frame.getBoundingClientRect().height);
    return Math.max(320, h);
  }

  function syncHeight() {
    if (!instance || !host || isViewer) return;
    try { instance.setHeight(currentFrameHeight() + 'px'); } catch (_) {}
  }

  function bindResize() {
    if (resizeBound) return;
    resizeBound = true;
    window.addEventListener('resize', () => syncHeight());
  }

  // --- image-ref mapping ---------------------------------------------------
  // Canonical storage: markdown uses "images/<imageId>.<ext>". Toast renders such
  // refs as-is, which 404s — so display markdown maps those refs to the API image
  // route (/api/documents/<id>/images/<imageId>). On save, the canonical form is
  // recovered by inverting the mapping (extensions tracked in imageExtById).
  function canonicalToDisplay(md) {
    if (!md || !currentDocId) return md || '';
    let out = md.replace(/images\/([A-Za-z0-9_-]+)\.(png|jpe?g|gif|webp)/gi, (m, id, ext) => {
      imageExtById.set(id, ext.toLowerCase());
      return `/api/documents/${encodeURIComponent(currentDocId)}/images/${encodeURIComponent(id)}`;
    });
    out = out.replace(/supplementary\/([A-Za-z0-9._-]+)/g, (m, name) => {
      return `/api/documents/${encodeURIComponent(currentDocId)}/supplementary/${encodeURIComponent(name)}`;
    });
    return out;
  }

  function displayToCanonical(md) {
    if (!md) return '';
    let out = md.replace(/\/api\/documents\/[^/)]+\/images\/([A-Za-z0-9_-]+)/g, (m, id) => {
      const ext = imageExtById.get(id) || 'png';
      return `images/${id}.${ext}`;
    });
    out = out.replace(/\/api\/documents\/[^/)]+\/supplementary\/([A-Za-z0-9._-]+)/g, (m, name) => {
      return `supplementary/${name}`;
    });
    return out;
  }

  // --- upload flow ----------------------------------------------------------
  function uploadImageFile(file, callback) {
    pendingFile = file;
    pendingCallback = callback;
    if (onImagePromptShowCb) onImagePromptShowCb(file);
  }

  async function submitImageDescription(description) {
    const file = pendingFile;
    const callback = pendingCallback;
    pendingFile = null;
    pendingCallback = null;
    if (!file || !callback) return;
    const desc = (description || '').trim();
    if (!desc) {
      if (onErrorCb) onErrorCb('Image description is required.');
      if (onImageErrorCb) onImageErrorCb('Image description is required.');
      if (onImagePromptHideCb) onImagePromptHideCb();
      return;
    }
    try {
      const form = new FormData();
      form.append('image', file, file.name);
      form.append('description', desc);
      const res = await fetch(`/api/documents/${encodeURIComponent(currentDocId)}/images`, {
        method: 'POST',
        body: form,
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(data?.error || `Upload failed (HTTP ${res.status})`);
      }
      const imageId = data.imageId;
      // Use the canonical extension returned by the server (the file is stored
      // with it, e.g. .jpg for JPEGs) — never the original filename's extension.
      const ext = (data.ext || '').replace(/^\./, '') || (file.name.split('.').pop() || 'png').toLowerCase();
      imageExtById.set(imageId, ext);
      const apiUrl = `/api/documents/${encodeURIComponent(currentDocId)}/images/${encodeURIComponent(imageId)}`;
      callback(apiUrl, desc);
      if (onImagePromptHideCb) onImagePromptHideCb();
    } catch (err) {
      const msg = err && err.message ? err.message : String(err);
      if (onErrorCb) onErrorCb(msg);
      if (onImageErrorCb) onImageErrorCb(msg);
      if (onImagePromptHideCb) onImagePromptHideCb();
    }
  }

  function cancelImagePrompt() {
    const hadPending = !!pendingCallback;
    pendingFile = null;
    pendingCallback = null;
    if (hadPending && onErrorCb) onErrorCb('Image upload cancelled.');
    if (onImagePromptHideCb) onImagePromptHideCb();
  }

  // --- instance lifecycle ----------------------------------------------------
  function destroyInstance() {
    if (instance) {
      try { instance.destroy(); } catch (_) {}
      instance = null;
    }
    if (host) host.style.height = '';
    isViewer = false;
  }

  function createViewer() {
    // No explicit height — the read-only pane wraps the document naturally
    // and the page scrolls (see `body:not(.is-editing)` in app.css).
    if (host) host.style.height = '';
    instance = toastui.Editor.factory({
      el: host,
      viewer: true,
      initialValue: canonicalToDisplay(currentBody),
      usageStatistics: false,
    });
    isViewer = true;
  }

  function createEditor() {
    changeSuppressed = true;
    instance = new toastui.Editor({
      el: host,
      height: currentFrameHeight() + 'px',
      initialEditType: 'wysiwyg',
      previewStyle: 'vertical',
      initialValue: canonicalToDisplay(currentBody),
      placeholder: 'Write your document…',
      usageStatistics: false,
    });
    isViewer = false;
    instance.on('change', () => {
      if (changeSuppressed) return;
      let value;
      try { value = displayToCanonical(instance.getMarkdown()); } catch (_) { return; }
      if (value === currentBody) return;
      currentBody = value;
      if (onChangeCb) onChangeCb(value);
    });
    if (allowImages && currentDocId) {
      instance.addHook('addImageBlobHook', (file, callback) => uploadImageFile(file, callback));
    } else if (!allowImages) {
      // No images at all (e.g. the template editor) — reject the blob with a
      // message rather than inserting an unresolvable blob URL.
      instance.addHook('addImageBlobHook', () => {
        if (onErrorCb) onErrorCb('Images are not supported here.');
      });
    }
    bindResize();
    requestAnimationFrame(() => syncHeight());
    // After the editor settles, re-sync the canonical body to its own
    // serialization so later dirty-tracking compares like-for-like. Changes
    // arriving in the settle window are ignored.
    setTimeout(() => {
      changeSuppressed = false;
      try {
        const readBack = displayToCanonical(instance.getMarkdown());
        if (typeof readBack === 'string') currentBody = readBack;
      } catch (_) {}
    }, 60);
  }

  function init(opts) {
    if (!opts || !opts.container) throw new Error('Editor.init: container required');
    destroyInstance();
    imageExtById.clear();
    currentDocId = opts.docId || null;
    allowImages = opts.allowImages !== false;
    currentBody = '';
    changeSuppressed = false;
    host = opts.container;
    onChangeCb = opts.onChange || null;
    onErrorCb = opts.onError || null;
    onImagePromptShowCb = opts.onImagePromptShow || null;
    onImagePromptHideCb = opts.onImagePromptHide || null;
    onImageErrorCb = opts.onImageError || (() => {});
    pendingFile = null;
    pendingCallback = null;

    // start read-only; applyLockUI takes over from here
    createViewer();
    return instance;
  }

  function setValue(v) {
    currentBody = (v == null ? '' : v);
    if (!instance) return;
    if (isViewer) {
      // viewer is immutable — recreate with the new content
      destroyInstance();
      createViewer();
      return;
    }
    changeSuppressed = true;
    try {
      if (typeof instance.setMarkdown === 'function') {
        instance.setMarkdown(canonicalToDisplay(currentBody));
      } else if (typeof instance.setHTML === 'function') {
        instance.setHTML(canonicalToDisplay(currentBody));
      }
    } finally {
      changeSuppressed = false;
    }
    // re-sync the canonical body to the editor's own serialization so the
    // dirty-tracking compares like-for-like
    try {
      const readBack = displayToCanonical(instance.getMarkdown());
      if (typeof readBack === 'string') currentBody = readBack;
    } catch (_) {}
  }

  function getValue() {
    if (!instance) return currentBody;
    if (isViewer) return currentBody;
    try {
      return displayToCanonical(instance.getMarkdown());
    } catch (_) {
      return currentBody;
    }
  }

  function setReadOnly(bool) {
    if (bool === isViewer) return;
    currentBody = getValue();
    destroyInstance();
    if (bool) createViewer();
    else createEditor();
  }

  function setDocId(id) { currentDocId = id || null; }

  return {
    init,
    destroy: destroyInstance,
    getValue,
    setValue,
    setReadOnly,
    setDocId,
    submitImageDescription,
    cancelImagePrompt,
    getInstance: () => instance,
    get readiness() { return !!instance; },
  };
})();
