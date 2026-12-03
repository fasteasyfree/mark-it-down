// Dev-mode user switcher (spec §7). Reads the configured dev accounts from
// /api/auth/accounts and lets the user pick one; the choice is persisted in
// localStorage and sent as the X-Dev-User header on every API request (see
// api.js). Only the configured dev accounts are offered — the backend never
// trusts anything else.
const UserSwitcher = (function () {
  const STORAGE_KEY = 'mdk-user';
  let accounts = [];
  let current = null;

  function roleOf(username) {
    const a = accounts.find((x) => x.username === username);
    return a ? a.role : null;
  }

  function currentUser() { return current; }
  function currentRole() { return current ? roleOf(current) : null; }

  function setUser(name) {
    if (!name) return;
    current = name;
    try { localStorage.setItem(STORAGE_KEY, name); } catch (_) {}
    apply();
    if (typeof window.onUserChanged === 'function') window.onUserChanged();
  }

  function apply() {
    const sel = document.getElementById('user-switcher');
    const chip = document.getElementById('user-role-chip');
    if (!sel) return;
    if (!accounts.length) {
      sel.hidden = true;
      if (chip) chip.hidden = true;
      return;
    }
    sel.hidden = false;
    sel.innerHTML = '';
    for (const a of accounts) {
      const o = document.createElement('option');
      o.value = a.username;
      o.textContent = `${a.username} (${a.role})`;
      sel.appendChild(o);
    }
    if (!current || !accounts.some((a) => a.username === current)) {
      const saved = (() => { try { return localStorage.getItem(STORAGE_KEY); } catch (_) { return null; } })();
      current = saved && accounts.some((a) => a.username === saved) ? saved : accounts[0].username;
    }
    sel.value = current;
    sel.onchange = () => setUser(sel.value);
    if (chip) {
      chip.hidden = false;
      chip.textContent = roleOf(current) || '';
      chip.className = 'chip chip-role role-' + (roleOf(current) || 'viewer');
    }
    const mgmtBtn = document.getElementById('btn-management');
    if (mgmtBtn) mgmtBtn.hidden = (roleOf(current) !== 'admin');
  }

  function load() {
    return fetch('/api/auth/accounts')
      .then((r) => (r.ok ? r.json() : { accounts: [] }))
      .then((d) => {
        accounts = Array.isArray(d.accounts) ? d.accounts : [];
        const saved = (() => { try { return localStorage.getItem(STORAGE_KEY); } catch (_) { return null; } })();
        if (saved && accounts.some((a) => a.username === saved)) current = saved;
        else if (accounts.length) current = accounts[0].username;
        apply();
        if (typeof window.onUserChanged === 'function') window.onUserChanged();
        return accounts;
      })
      .catch(() => { accounts = []; apply(); return []; });
  }

  return { load, currentUser, currentRole, setUser, get accounts() { return accounts; } };
})();
window.UserSwitcher = UserSwitcher;
