// Management page — admin-only. Shows schedule information (last run,
// status, manual invocation) and an editable config form that writes the
// config back to disk and applies live changes to the running system.
(function () {
  'use strict';

  const $ = (sel) => document.querySelector(sel);

  const els = {
    banner: $('#mgmt-banner'),
    denied: $('#mgmt-denied'),
    content: $('#mgmt-content'),
    jobs: $('#mgmt-jobs'),
    newTemplate: $('#mgmt-new-template'),
    templates: $('#mgmt-templates'),
    templateEditor: $('#mgmt-template-editor'),
    templateTitle: $('#mgmt-template-title'),
    templateFrame: $('#mgmt-template-frame'),
    templateContainer: $('#mgmt-template-container'),
    templateSave: $('#mgmt-template-save'),
    templateCancel: $('#mgmt-template-cancel'),
    form: $('#mgmt-config-form'),
    apply: $('#mgmt-apply'),
    reload: $('#mgmt-reload'),
    fields: {
      lockTTL: $('#cfg-lock-ttl'),
      lockConfirm: $('#cfg-lock-confirm'),
      tempMaxAge: $('#cfg-temp-max-age'),
      logLevel: $('#cfg-log-level'),
      logRetention: $('#cfg-log-retention'),
      importFolder: $('#cfg-import-folder'),
      importInterval: $('#cfg-import-interval'),
      maxVersions: $('#cfg-max-versions'),
      systemTagsFile: $('#cfg-system-tags-file'),
      mandatoryTags: $('#cfg-mandatory-tags'),
      templateDir: $('#cfg-template-dir'),
      defaultTemplate: $('#cfg-default-template'),
      rayomdPath: $('#cfg-rayomd-path'),
      maxSupplementary: $('#cfg-max-supplementary'),
      deletedRetention: $('#cfg-deleted-retention'),
    },
  };

  const JOB_LABELS = {
    scanner: 'Scanner',
    lockReaper: 'Lock reaper',
    tempSweeper: 'Temp sweeper',
    linkCleanup: 'Link cleanup',
    reconciler: 'Reconciler',
    cacheRebuilder: 'Cache rebuilder',
    logPurging: 'Log purging',
    importer: 'Document importer',
    deletedPurge: 'Deleted-document purge',
  };

  // Built-in descriptions — used when config.json has no jobDescriptions entry
  // for a job (or no jobDescriptions block at all).
  const DEFAULT_JOB_DESCRIPTIONS = {
    scanner: 'Walks the library and refreshes document health/shard state.',
    lockReaper: 'Releases expired checkouts and clears their persisted lock state.',
    tempSweeper: 'Removes temporary-version files older than the max temp age.',
    linkCleanup: 'Deletes images and supplementary files no longer referenced by links (any markdown version, current or historical).',
    reconciler: 'Reconciles on-disk document state with the cache (or the database, if enabled).',
    cacheRebuilder: 'Rebuilds the cache from the filesystem.',
    logPurging: 'Deletes log files older than the configured retention window.',
    importer: 'Imports markdown files from the import folder into the library.',
    deletedPurge: 'Deletes documents that have been in the trash folder longer than the configured retention window.',
  };

  // jobs with an inline interval editor in the job list (the importer job's
  // interval is configured through the Configuration form instead)
  const EDITABLE_INTERVALS = ['scanner', 'lockReaper', 'tempSweeper', 'linkCleanup', 'reconciler', 'cacheRebuilder', 'logPurging', 'deletedPurge'];

  let editing = false;
  let stateConfig = null;

  function showBanner(msg, kind) {
    els.banner.hidden = false;
    els.banner.className = 'global-banner' + (kind === 'warn' ? ' warn' : '');
    els.banner.textContent = msg;
    setTimeout(() => { els.banner.hidden = true; }, 8000);
  }

  function showError(msg) { showBanner(msg, 'warn'); }

  function fmtInterval(secs) {
    const n = Number(secs) || 0;
    if (n <= 0) return 'disabled';
    if (n < 60) return `${n} s`;
    const mins = Math.floor(n / 60);
    const hours = Math.floor(mins / 60);
    const days = Math.floor(hours / 24);
    if (days >= 1) {
      const rem = hours % 24;
      return rem ? `${days} d ${rem} h` : `${days} d`;
    }
    if (hours >= 1) {
      const rem = mins % 60;
      return rem ? `${hours} h ${rem} min` : `${hours} h`;
    }
    return `${mins} min`;
  }

  function relTime(iso) {
    if (!iso) return 'never';
    const d = new Date(iso);
    if (isNaN(d)) return '—';
    const diff = Date.now() - d.getTime();
    if (diff < 60 * 1000) return 'just now';
    if (diff < 60 * 60 * 1000) return `${Math.floor(diff / 60000)} min ago`;
    if (diff < 24 * 60 * 60 * 1000) return `${Math.floor(diff / 3600000)} hr ago`;
    return `${Math.floor(diff / 86400000)} d ago`;
  }

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  function statusBadge(status) {
    const map = {
      ok: ['ok', 'fa-check'],
      failed: ['failed', 'fa-triangle-exclamation'],
      panicked: ['failed', 'fa-triangle-exclamation'],
      never: ['never', 'fa-clock'],
    };
    const [cls, icon] = map[status] || ['never', 'fa-clock'];
    const chip = el('span', `mgmt-status mgmt-status-${cls}`);
    chip.innerHTML = `<i class="fa-solid ${icon}" aria-hidden="true"></i> ${status || 'never'}`;
    return chip;
  }

  function jobDescription(j) {
    const fromConfig = (stateConfig && stateConfig.jobDescriptions && stateConfig.jobDescriptions[j.name]) || '';
    return fromConfig || DEFAULT_JOB_DESCRIPTIONS[j.name] || '';
  }

  // Tracks which job rows are expanded so the expanded state survives
  // list re-renders (e.g. after a save or a manual run).
  const expandedJobs = new Set();

  function renderJobs(statuses) {
    els.jobs.innerHTML = '';
    if (!statuses || !statuses.length) {
      els.jobs.appendChild(el('p', 'mgmt-empty', 'No jobs registered.'));
      return;
    }
    for (const j of statuses) {
      const row = el('div', 'mgmt-job');

      // Line: title + details + status pill + Run now, wrapping when narrow.
      const line = el('div', 'mgmt-job-line');
      line.appendChild(el('strong', 'mgmt-job-name', JOB_LABELS[j.name] || j.name));

      const details_ = el('span', 'mgmt-job-details');
      const metaItems = [
        ['Interval:', fmtInterval(j.intervalSeconds)],
        ['Last run:', relTime(j.lastRunAt)],
        ['Runs:', String(j.runCount || 0)],
      ];
      for (let i = 0; i < metaItems.length; i++) {
        if (i) details_.appendChild(document.createTextNode(' · '));
        const item = el('span', 'mgmt-job-meta-item');
        item.appendChild(el('strong', 'mgmt-job-meta-label', metaItems[i][0]));
        item.appendChild(document.createTextNode(' ' + metaItems[i][1]));
        details_.appendChild(item);
      }
      details_.appendChild(document.createTextNode(` · ${j.lastDurationMs || 0} ms`));
      line.appendChild(details_);

      line.appendChild(statusBadge(j.lastStatus));

      if (j.lastError) {
        line.appendChild(el('span', 'mgmt-job-error', j.lastError));
      }

      // Run now — always visible, pushed to the right of the line.
      const actions = el('div', 'mgmt-job-actions');
      const btn = el('button', 'btn btn-sm btn-outline', '▶ Run now');
      btn.type = 'button';
      btn.addEventListener('click', () => runJob(j.name, btn));
      actions.appendChild(btn);
      line.appendChild(actions);

      row.appendChild(line);

      // Expandable: description + interval editor.
      const details = document.createElement('details');
      details.className = 'mgmt-job-expand';
      details.open = expandedJobs.has(j.name);
      details.addEventListener('toggle', () => {
        if (details.open) expandedJobs.add(j.name);
        else expandedJobs.delete(j.name);
      });
      const hasEditor = EDITABLE_INTERVALS.includes(j.name);
      details.appendChild(el('summary', 'mgmt-job-expand-summary', hasEditor ? 'Edit interval' : 'Details'));

      const desc = jobDescription(j);
      if (desc) details.appendChild(el('p', 'mgmt-job-desc', desc));

      if (hasEditor) {
        const jobForm = el('form', 'mgmt-interval-form');
        jobForm.noValidate = true;
        const input = document.createElement('input');
        input.type = 'number';
        input.min = '0';
        input.step = '1';
        input.value = j.intervalSeconds != null ? String(j.intervalSeconds) : '0';
        input.setAttribute('aria-label', `${JOB_LABELS[j.name] || j.name} interval (seconds)`);
        input.placeholder = 'secs';
        const hint = el('span', 'mgmt-interval-hint', fmtInterval(input.value));
        input.addEventListener('input', () => { hint.textContent = fmtInterval(input.value); });
        const inputRow = el('div', 'mgmt-interval-row');
        inputRow.appendChild(input);
        const saveBtn = el('button', 'btn btn-sm btn-primary', 'Save');
        saveBtn.type = 'submit';
        inputRow.appendChild(saveBtn);
        jobForm.appendChild(inputRow);
        jobForm.appendChild(hint);
        jobForm.addEventListener('submit', (evt) => {
          evt.preventDefault();
          saveInterval(j.name, input, saveBtn, hint);
        });
        details.appendChild(jobForm);
      }

      row.appendChild(details);
      els.jobs.appendChild(row);
    }
  }

  // Save a single job's interval through the config endpoint.
  async function saveInterval(name, input, btn, hint) {
    const seconds = parseInt(input.value, 10) || 0;
    if (btn) { btn.disabled = true; btn.textContent = 'Saving…'; }
    try {
      const res = await Api.management.postConfig({ jobIntervalsSeconds: { [name]: seconds } });
      if (hint) hint.textContent = fmtInterval(seconds);
      const snapshot = res && res.config;
      if (snapshot) stateConfig = snapshot;
      showBanner(`“${JOB_LABELS[name] || name}” interval updated to ${fmtInterval(seconds)}.`);
      // Refresh the list so the new value and status line are reflected.
      setTimeout(loadJobs, 400);
    } catch (err) {
      showError(`Failed to update interval: ${err.message}`);
      if (hint) hint.textContent = fmtInterval(parseInt(input.value, 10) || 0);
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = 'Save'; }
    }
  }

  // --- templates ---
  let currentTemplate = null;  // name of the template currently being edited
  let editingNew = false;      // true when the editor is being used to create a new template

  function closeTemplateEditor() {
    try { if (typeof Editor !== 'undefined') Editor.destroy(); } catch (_) {}
    currentTemplate = null;
    editingNew = false;
    if (els.templateSave) { els.templateSave.textContent = 'Save'; els.templateSave.disabled = false; }
    if (els.newTemplate) els.newTemplate.disabled = false;
    if (els.templateEditor) els.templateEditor.hidden = true;
    if (els.templates) els.templates.hidden = false;
  }

  function renderTemplates(templates) {
    const list = els.templates;
    if (!list) return;
    list.innerHTML = '';
    if (!templates || !templates.length) {
      list.appendChild(el('p', 'mgmt-empty', 'No templates found in the templates folder.'));
      return;
    }
    for (const t of templates) {
      const card = document.createElement('button');
      card.type = 'button';
      card.className = 'recent-card mgmt-template-card';
      card.setAttribute('aria-label', `Edit template ${t.label || t.name}`);

      const thumb = el('span', 'recent-thumb', (t.label || t.name || '?').trim()[0].toUpperCase());
      thumb.setAttribute('aria-hidden', 'true');

      const meta = el('span', 'recent-meta');
      meta.appendChild(el('span', 'recent-title', t.label || t.name));
      meta.appendChild(el('span', 'recent-date', t.name));

      card.appendChild(thumb);
      card.appendChild(meta);

      // hover preview — same visual pattern as the homepage cards
      const preview = el('span', 'recent-preview');
      preview.setAttribute('aria-hidden', 'true');
      preview.appendChild(el('span', 'recent-preview-thumb', (t.label || t.name || '?').trim()[0].toUpperCase()));
      const previewBody = el('span', 'recent-preview-body');
      previewBody.appendChild(el('span', 'recent-preview-title', t.label || t.name));
      if (t.snippet) {
        previewBody.appendChild(el('span', 'recent-preview-snippet', t.snippet));
      }
      if (t.modTime) {
        previewBody.appendChild(el('span', 'recent-preview-when', `Modified ${t.modTime}`));
      }
      preview.appendChild(previewBody);
      card.appendChild(preview);

      card.addEventListener('click', () => openTemplateEditor(t.name, t.label));
      list.appendChild(card);
    }
  }

  async function loadTemplates() {
    try {
      const res = await Api.management.listTemplates();
      renderTemplates(res.templates || []);
    } catch (err) {
      showError('Failed to load templates: ' + err.message);
    }
  }

  async function openTemplateEditor(name, label) {
    try {
      const res = await Api.management.getTemplate(name);
      if (!res) throw new Error('template not found');
      currentTemplate = name;
      editingNew = false;
      if (els.newTemplate) els.newTemplate.disabled = true;
      els.templates.hidden = true;
      els.templateEditor.hidden = false;
      els.templateTitle.textContent = res.label || res.name || name;
      // Freshly mount the Toast editor (no images, no supplementary files).
      Editor.init({
        container: els.templateContainer,
        docId: null,
        allowImages: false,
        onError: (msg) => showBanner(msg, 'warn'),
      });
      Editor.setReadOnly(false);
      Editor.setValue(res.content || '');
      els.templateSave.disabled = false;
      els.templateSave.textContent = 'Save';
    } catch (err) {
      showError('Failed to open template: ' + err.message);
      currentTemplate = null;
      editingNew = false;
      if (els.newTemplate) els.newTemplate.disabled = false;
      els.templates.hidden = false;
      els.templateEditor.hidden = true;
    }
  }

  async function saveTemplate() {
    const btn = els.templateSave;
    btn.disabled = true;
    try {
      const content = Editor.getValue();
      if (editingNew) {
        const res = await Api.management.createTemplate(content);
        showBanner(`Template “${res.name}” created.`);
        closeTemplateEditor();
        await loadTemplates();
      } else {
        await Api.management.saveTemplate(currentTemplate, content);
        showBanner(`Template “${currentTemplate}” saved.`);
        closeTemplateEditor();
        await loadTemplates();
      }
    } catch (err) {
      showError('Failed to save template: ' + err.message);
      btn.disabled = false;
      btn.textContent = editingNew ? 'Create' : 'Save';
    }
  }

  function openNewTemplateEditor() {
    currentTemplate = null;
    editingNew = true;
    if (els.newTemplate) els.newTemplate.disabled = true;
    els.templates.hidden = true;
    els.templateEditor.hidden = false;
    els.templateTitle.textContent = 'New template';
    Editor.init({
      container: els.templateContainer,
      docId: null,
      allowImages: false,
      onError: (msg) => showBanner(msg, 'warn'),
    });
    Editor.setReadOnly(false);
    Editor.setValue('');
    els.templateSave.disabled = false;
    els.templateSave.textContent = 'Create';
  }

  if (els.newTemplate) {
    els.newTemplate.addEventListener('click', openNewTemplateEditor);
  }

  if (els.templateSave) {
    els.templateSave.addEventListener('click', saveTemplate);
  }
  if (els.templateCancel) {
    els.templateCancel.addEventListener('click', () => {
      closeTemplateEditor();
    });
  }

  async function runJob(name, btn) {
    if (btn) { btn.disabled = true; btn.textContent = 'Starting…'; }
    try {
      await Api.management.runJob(name);
      showBanner(`Job “${name}” started.`);
    } catch (err) {
      showError(`Failed to start job “${name}”: ${err.message}`);
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = '▶ Run now'; }
      // refresh shortly after a manual run
      setTimeout(loadJobs, 800);
    }
  }

  function fillConfig(config) {
    if (!config) return;
    stateConfig = config;
    els.fields.lockTTL.value = config.lockTTLSeconds != null ? String(config.lockTTLSeconds) : '';
    els.fields.lockConfirm.value = config.lockConfirmTimeoutSeconds != null ? String(config.lockConfirmTimeoutSeconds) : '';
    els.fields.tempMaxAge.value = config.tempFileMaxAgeSeconds != null ? String(config.tempFileMaxAgeSeconds) : '';
    els.fields.logLevel.value = config.logLevel || 'info';
    els.fields.logRetention.value = config.logRetentionDays != null ? String(config.logRetentionDays) : '';
    els.fields.importFolder.value = config.importFolder || '';
    els.fields.importInterval.value = config.importScanIntervalSeconds != null ? String(config.importScanIntervalSeconds) : '';
    els.fields.maxVersions.value = config.maxVersionsPerDocument != null ? String(config.maxVersionsPerDocument) : '';
    els.fields.systemTagsFile.value = config.systemTagsFile || '';
    els.fields.mandatoryTags.value = Array.isArray(config.mandatoryTags) ? config.mandatoryTags.join(', ') : (config.mandatoryTags || '');
    els.fields.templateDir.value = config.templateDirectory || '';
    els.fields.rayomdPath.value = config.rayomdPath || '';
    els.fields.maxSupplementary.value = config.maxSupplementaryMiB != null ? String(config.maxSupplementaryMiB) : '';
    els.fields.deletedRetention.value = config.deletedDocumentsRetentionDays != null ? String(config.deletedDocumentsRetentionDays) : '';
    loadTemplateOptions(config.defaultTemplate || '').catch(() => {});
    loadJobs(); // refresh the job list so any new descriptions appear (intervals are rendered inline per job)
  }

  // Populate the default-template dropdown from the live templates folder.
  async function loadTemplateOptions(selected) {
    const select = els.fields.defaultTemplate;
    if (!select) return;
    // Preserve the currently selected value across reloads.
    const current = selected != null ? selected : select.value;
    select.innerHTML = '<option value="">Blank (no default)</option>';
    try {
      const res = await Api.listTemplates();
      for (const t of res.templates || []) {
        const opt = document.createElement('option');
        opt.value = t.name;
        opt.textContent = t.label || t.name;
        select.appendChild(opt);
      }
    } catch (_) {
      // leave the dropdown with just the Blank option
    }
    if (current && !Array.from(select.options).some((o) => o.value === current)) {
      // The configured default is no longer present — keep it as a disabled
      // option so the user sees it and can re-pick.
      const opt = document.createElement('option');
      opt.value = current;
      opt.textContent = `${current} (missing)`;
      select.appendChild(opt);
    }
    if (current) select.value = current;
  }

  async function loadJobs() {
    try {
      const res = await Api.management.jobs();
      renderJobs(res.jobs || []);
    } catch (err) {
      showError('Failed to load jobs: ' + err.message);
    }
  }

  async function loadConfig() {
    try {
      const res = await Api.management.getConfig();
      fillConfig(res.config);
    } catch (err) {
      showError('Failed to load configuration: ' + err.message);
    }
  }

  function currentFormConfig() {
    return {
      lockTTLSeconds: parseInt(els.fields.lockTTL.value, 10) || 0,
      lockConfirmTimeoutSeconds: parseInt(els.fields.lockConfirm.value, 10) || 0,
      tempFileMaxAgeSeconds: parseInt(els.fields.tempMaxAge.value, 10) || 0,
      logLevel: els.fields.logLevel.value,
      logRetentionDays: parseInt(els.fields.logRetention.value, 10) || 0,
      importFolder: els.fields.importFolder.value.trim(),
      importScanIntervalSeconds: parseInt(els.fields.importInterval.value, 10) || 0,
      maxVersionsPerDocument: parseInt(els.fields.maxVersions.value, 10) || 0,
      systemTagsFile: els.fields.systemTagsFile.value.trim(),
      mandatoryTags: els.fields.mandatoryTags.value.split(',').map((t) => t.trim()).filter(Boolean),
      templateDirectory: els.fields.templateDir.value.trim(),
      defaultTemplate: els.fields.defaultTemplate.value.trim(),
      rayomdPath: els.fields.rayomdPath.value.trim(),
      maxSupplementaryMiB: parseInt(els.fields.maxSupplementary.value, 10) || 0,
      deletedDocumentsRetentionDays: parseInt(els.fields.deletedRetention.value, 10) || 0,
    };
  }

  async function applyConfig(evt) {
    evt.preventDefault();
    if (editing) return;
    editing = true;
    els.apply.disabled = true;
    els.apply.textContent = 'Applying…';
    try {
      const payload = currentFormConfig();
      const res = await Api.management.postConfig(payload);
      fillConfig(res.config);
      showBanner('Configuration applied: file written and live values updated.');
      // Re-render the job list (descriptions + intervals come from the snapshot).
      renderJobs((await Api.management.jobs()).jobs || []);
    } catch (err) {
      showError('Configuration not applied: ' + err.message);
    } finally {
      editing = false;
      els.apply.disabled = false;
      els.apply.textContent = 'Apply configuration';
    }
  }

  // --- gating: admin only (server enforces; this avoids a scary error flash) ---
  function gateAndLoad() {
    const role = window.UserSwitcher && typeof window.UserSwitcher.currentRole === 'function'
      ? window.UserSwitcher.currentRole()
      : null;
    if (role !== 'admin') {
      els.content.hidden = true;
      els.denied.hidden = false;
      return;
    }
    els.denied.hidden = true;
    els.content.hidden = false;
    loadJobs();
    loadTemplates();
    loadConfig();
  }

  els.form.addEventListener('submit', applyConfig);
  els.reload.addEventListener('click', () => { loadConfig(); loadJobs(); showBanner('Reloaded from file.'); });

  window.onUserChanged = () => gateAndLoad();
  UserSwitcher.load().then(() => gateAndLoad());
})();
