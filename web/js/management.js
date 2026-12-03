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
    form: $('#mgmt-config-form'),
    intervalFields: $('#mgmt-interval-fields'),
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
    },
  };

  const JOB_LABELS = {
    scanner: 'Scanner',
    lockReaper: 'Lock reaper',
    tempSweeper: 'Temp sweeper',
    imageCleanup: 'Image cleanup',
    reconciler: 'Reconciler',
    cacheRebuilder: 'Cache rebuilder',
    logPurging: 'Log purging',
    importer: 'Document importer',
  };

  // jobs editable via the form (the importer job is Stage 3 — shown when present)
  const EDITABLE_INTERVALS = ['scanner', 'lockReaper', 'tempSweeper', 'imageCleanup', 'reconciler', 'cacheRebuilder', 'logPurging'];

  let editing = false;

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

  function fmtDate(iso) {
    if (!iso) return '—';
    const d = new Date(iso);
    if (isNaN(d)) return iso;
    return d.toLocaleString();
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

  function renderJobs(statuses) {
    els.jobs.innerHTML = '';
    if (!statuses || !statuses.length) {
      els.jobs.appendChild(el('p', 'mgmt-empty', 'No jobs registered.'));
      return;
    }
    for (const j of statuses) {
      const row = el('div', 'mgmt-job');

      const head = el('div', 'mgmt-job-head');
      const title = el('strong', 'mgmt-job-name', j.name);
      const label = el('span', 'mgmt-job-label', JOB_LABELS[j.name] || '');
      head.appendChild(title);
      if (label.textContent) head.appendChild(label);
      row.appendChild(head);

      const body = el('div', 'mgmt-job-body');
      const meta = el('div', 'mgmt-job-meta');
      meta.appendChild(el('span', '', `Interval: ${fmtInterval(j.intervalSeconds)}`));
      meta.appendChild(el('span', '', `Last run: ${relTime(j.lastRunAt)}`));
      meta.appendChild(el('span', '', `Runs: ${j.runCount || 0}`));
      body.appendChild(meta);

      const foot = el('div', 'mgmt-job-foot');
      foot.appendChild(statusBadge(j.lastStatus));
      if (j.lastError) {
        foot.appendChild(el('span', 'mgmt-job-error', j.lastError));
      }
      foot.appendChild(el('span', 'mgmt-job-duration', `${j.lastDurationMs || 0} ms`));
      body.appendChild(foot);

      const btn = el('button', 'btn btn-sm btn-outline', '▶ Run now');
      btn.type = 'button';
      btn.addEventListener('click', () => runJob(j.name, btn));
      row.appendChild(body);
      row.appendChild(btn);
      els.jobs.appendChild(row);
    }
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

  function renderIntervalInputs(config) {
    els.intervalFields.innerHTML = '';
    const vals = (config && config.jobIntervalsSeconds) || {};
    for (const key of EDITABLE_INTERVALS) {
      const wrap = el('label', 'mgmt-interval-field');
      wrap.appendChild(el('span', 'mgmt-interval-label', JOB_LABELS[key] || key));
      const input = document.createElement('input');
      input.type = 'number';
      input.min = '0';
      input.step = '1';
      input.dataset.jobInterval = key;
      input.value = vals[key] != null ? String(vals[key]) : '0';
      wrap.appendChild(input);
      els.intervalFields.appendChild(wrap);
    }
  }

  function fillConfig(config) {
    if (!config) return;
    renderIntervalInputs(config);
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
    els.fields.maxSupplementary.value = config.maxSupplementaryBytes != null ? String(config.maxSupplementaryBytes) : '';
    loadTemplateOptions(config.defaultTemplate || '').catch(() => {});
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
    const intervals = {};
    els.intervalFields.querySelectorAll('input[data-job-interval]').forEach((input) => {
      intervals[input.dataset.jobInterval] = parseInt(input.value, 10) || 0;
    });
    return {
      jobIntervalsSeconds: intervals,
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
      maxSupplementaryBytes: parseInt(els.fields.maxSupplementary.value, 10) || 0,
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
    loadConfig();
  }

  els.form.addEventListener('submit', applyConfig);
  els.reload.addEventListener('click', () => { loadConfig(); loadJobs(); showBanner('Reloaded from file.'); });

  window.onUserChanged = () => gateAndLoad();
  UserSwitcher.load().then(() => gateAndLoad());
})();
