/* Recently-worked-on documents — stored in localStorage (used by the home
   page). Entries are {id, title, updatedAt}; max 6, most recent first. */
(function () {
  'use strict';
  var KEY = 'mdk_recent';
  var MAX = 6;

  function read() {
    try {
      var list = JSON.parse(localStorage.getItem(KEY) || '[]');
      return Array.isArray(list) ? list : [];
    } catch (_) {
      return [];
    }
  }

  function write(list) {
    try { localStorage.setItem(KEY, JSON.stringify(list.slice(0, MAX))); } catch (_) {}
  }

  // push/move a doc to the front (most recent)
  function touch(entry) {
    if (!entry || !entry.id) return;
    var list = read().filter(function (d) { return d && d.id !== entry.id; });
    list.unshift({
      id: entry.id,
      title: entry.title || entry.id,
      updatedAt: entry.updatedAt || '',
    });
    write(list);
  }

  // drop entries whose id is not in existingIds; returns the surviving list
  function prune(existingIds) {
    var keep = new Set(existingIds || []);
    var list = read().filter(function (d) { return d && keep.has(d.id); });
    write(list);
    return list;
  }

  window.RecentDocs = { read: read, touch: touch, prune: prune, MAX: MAX };
})();
