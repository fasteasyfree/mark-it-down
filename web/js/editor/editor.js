// EasyMDE wrapper (spec §2.2). Owns the editor lifecycle, the image-upload
// flow, and the preview sanitizer. UI elements (prompts/banners) are
// page-local — no browser popups (alert/prompt/confirm) are used anywhere.
//
// Public API (window.Editor):
//   Editor.init({ textarea, docId, onChange, onError, onImagePromptShow,
//                 onImagePromptHide, onImageError })
//   Editor.ready
//   Editor.getValue()
//   Editor.setValue(text)
//   Editor.setReadOnly(bool)
//   Editor.toggleSideBySide? (not exposed — toolbar handles it)
//   Editor.destroy()
//   Editor.showImagePrompt(file) — from imageUploadFunction
//   Editor.submitImageDescription(description) — from the inline form
//   Editor.cancelImagePrompt()

const Editor = (() => {
  let instance = null;       // the EasyMDE instance
  let currentDocId = null;
  let scratchEnabled = false;
  let onChangeCb = null;
  let onErrorCb = null;
  let onImagePromptShowCb = null;
  let onImagePromptHideCb = null;
  let onImageErrorCb = null;

  // Pending upload state
  let pendingFile = null;
  let pendingOnSuccess = null;
  let pendingOnError = null;

  const ICON_MAP = {
    bold: 'fa-solid fa-bold',
    italic: 'fa-solid fa-italic',
    strikethrough: 'fa-solid fa-strikethrough',
    heading: 'fa-solid fa-heading',
    'heading-1': 'fa-solid fa-heading',
    'heading-2': 'fa-solid fa-heading',
    'heading-3': 'fa-solid fa-heading',
    code: 'fa-solid fa-code',
    quote: 'fa-solid fa-quote-left',
    'unordered-list': 'fa-solid fa-list-ul',
    'ordered-list': 'fa-solid fa-list-ol',
    'check-list': 'fa-solid fa-square-check',
    link: 'fa-solid fa-link',
    image: 'fa-solid fa-image',
    'upload-image': 'fa-solid fa-file-import',
    table: 'fa-solid fa-table',
    'horizontal-rule': 'fa-solid fa-minus',
    preview: 'fa-solid fa-eye',
    'side-by-side': 'fa-solid fa-columns',
    fullscreen: 'fa-solid fa-arrows-alt',
  };

  const TOOLBAR = [
    'bold', 'italic', 'strikethrough', 'heading-1', 'heading-2', 'heading-3',
    '|', 'unordered-list', 'ordered-list', 'check-list', 'quote', 'code',
    '|', 'link', 'upload-image', 'table', 'horizontal-rule',
    '|', 'preview', 'side-by-side', 'fullscreen',
  ];

  // --- preview sanitizer -------------------------------------------------
  // Parses the rendered HTML and removes anything that can execute or
  // escape the preview surface. DOM-based, never regex-based.
  function sanitizeHTML(html) {
    if (!html) return '';
    const doc = document.implementation.createHTMLDocument('');
    doc.body.innerHTML = html;
    const walk = (node) => {
      const toRemove = [];
      for (const el of node.children || []) {
        const tag = el.tagName.toLowerCase();
        // remove dangerous or unsupported elements
        if (['script', 'iframe', 'object', 'embed', 'form', 'input', 'button',
             'select', 'textarea', 'option', 'svg', 'math', 'style', 'link',
             'meta', 'base', 'frame', 'frameset', 'applet', 'noscript'].includes(tag)) {
          el.remove();
          continue;
        }
        // strip event handlers
        for (const attr of [...el.attributes]) {
          const name = attr.name.toLowerCase();
          if (name.startsWith('on')) el.removeAttribute(attr.name);
          // strip javascript: / data: uri attributes
          if (['href', 'src', 'action', 'formaction', 'poster'].includes(name)) {
            const v = attr.value.trim().toLowerCase();
            if (v.startsWith('javascript:') || v.startsWith('data:') || v.startsWith('vbscript:')) {
              el.removeAttribute(attr.name);
            }
          }
        }
        // disallow arbitrary remote images; only relative images/<id>.<ext>,
        // and remap them to the API image route so the preview can render them
        if (tag === 'img') {
          const src = el.getAttribute('src') || '';
          if (src && !/^images\/[A-Za-z0-9_.-]+\.(png|jpe?g|gif|webp)$/i.test(src)) {
            el.removeAttribute('src');
          } else if (src) {
            const mapped = imagesPreviewHandler(src);
            if (mapped && mapped !== src) el.setAttribute('src', mapped);
          }
          el.removeAttribute('srcset');
        }
        // disallow bare <a> targets that could navigate away from the doc
        if (tag === 'a' && el.getAttribute('target')) {
          el.setAttribute('target', '_blank');
          el.setAttribute('rel', 'noopener noreferrer');
        }
        walk(el);
      }
      return toRemove;
    };
    walk(doc.body);
    return doc.body.innerHTML;
  }

  // --- images in preview --------------------------------------------------
  function imagesPreviewHandler(src) {
    // map "images/<id>.<ext>" to the API image route (spec §5.3)
    const match = /^images\/([A-Za-z0-9_.-]+)(?:\.([A-Za-z0-9]+))?$/.exec((src || '').trim());
    if (!match || !currentDocId) return src;
    const imageId = src.replace(/^images\//, '').replace(/\.[^.]+$/, '');
    if (!imageId) return src;
    return `/api/documents/${encodeURIComponent(currentDocId)}/images/${encodeURIComponent(imageId)}`;
  }

  // --- upload flow ---------------------------------------------------------
  function uploadImageFunction(file, onSuccess, onError) {
    pendingFile = file;
    pendingOnSuccess = onSuccess;
    pendingOnError = onError;
    if (onImagePromptShowCb) onImagePromptShowCb(file);
  }

  async function submitImageDescription(description) {
    const file = pendingFile;
    const onSuccess = pendingOnSuccess;
    const onError = pendingOnError;
    pendingFile = null;
    pendingOnSuccess = null;
    pendingOnError = null;
    if (!file || !onSuccess) return;
    const desc = (description || '').trim();
    if (!desc) {
      if (onError) onError('Image description is required.');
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
      const ext = (file.name.split('.').pop() || 'png').toLowerCase();
      onSuccess(`images/${imageId}.${ext}`);
      if (onImagePromptHideCb) onImagePromptHideCb();
    } catch (err) {
      const msg = err && err.message ? err.message : String(err);
      if (onError) onError(msg);
      if (onImageErrorCb) onImageErrorCb(msg);
      // keep the prompt open? no — hide it; the error is shown in the banner.
      if (onImagePromptHideCb) onImagePromptHideCb();
    }
  }

  function cancelImagePrompt() {
    const hadPending = !!pendingOnSuccess;
    const onErr = pendingOnError;
    pendingFile = null;
    pendingOnSuccess = null;
    pendingOnError = null;
    if (hadPending && onErr) onErr('Image upload cancelled.');
    if (onImagePromptHideCb) onImagePromptHideCb();
  }

  // --- lifecycle -----------------------------------------------------------
  function init(opts) {
    if (!opts || !opts.textarea) throw new Error('Editor.init: textarea required');
    destroy();
    currentDocId = opts.docId || null;
    onChangeCb = opts.onChange || null;
    onErrorCb = opts.onError || null;
    onImagePromptShowCb = opts.onImagePromptShow || null;
    onImagePromptHideCb = opts.onImagePromptHide || null;
    onImageErrorCb = opts.onImageError || (() => {});
    pendingFile = null;
    pendingOnSuccess = null;
    pendingOnError = null;

    instance = new EasyMDE({
      element: opts.textarea,
      autoDownloadFontAwesome: false,
      autofocus: false,
      forceSync: false,
      spellChecker: true,
      lineWrapping: true,
      lineNumbers: false,
      placeholder: 'Write your document…',
      minHeight: '420px',
      previewImagesInEditor: true,
      imagesPreviewHandler: imagesPreviewHandler,
      promptURLs: false,
      uploadImage: true,
      imageMaxSize: 20 * 1024 * 1024,
      imageAccept: 'image/png, image/jpeg, image/gif, image/webp',
      imageUploadFunction: uploadImageFunction,
      imageTexts: {
        sbInit: 'Drop image, paste it, or browse to upload.',
        sbOnDragEnter: 'Drop image to upload it.',
        sbOnDrop: 'Uploading image…',
        sbProgress: 'Uploading: #progress#%',
        sbOnUploaded: 'Uploaded #image_name#',
      },
      autosave: null,
      status: ['lines', 'words', 'cursor'],
      toolbar: TOOLBAR,
      toolbarTips: true,
      iconClassMap: ICON_MAP,
      errorCallback: (msg) => { if (onErrorCb) onErrorCb(msg); },
      renderingConfig: {
        sanitizerFunction: sanitizeHTML,
        singleLineBreaks: true,
      },
    });

    instance.codemirror.on('change', () => {
      if (onChangeCb) onChangeCb(instance.value());
    });

    return instance;
  }

  function setDocId(id) { currentDocId = id || null; }

  function destroy() {
    if (instance) {
      try { instance.toTextArea(); } catch (_) {}
      try { instance.cleanup(); } catch (_) {}
      instance = null;
    }
    pendingFile = null;
    pendingOnSuccess = null;
    pendingOnError = null;
  }

  function getValue() { return instance ? instance.value() : ''; }
  function setValue(v) { if (instance) instance.value(v == null ? '' : v); }

  function setReadOnly(bool) {
    if (!instance) return;
    const cm = instance.codemirror;
    if (cm) {
      cm.setOption('readOnly', bool ? 'nocursor' : false);
      if (bool) {
        cm.refresh();
      }
    }
  }

  return {
    init,
    destroy,
    getValue,
    setValue,
    setReadOnly,
    setDocId,
    submitImageDescription,
    cancelImagePrompt,
    getInstance: () => instance,
  };
})();
