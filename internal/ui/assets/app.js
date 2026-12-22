/* oriel — progressive enhancement only. No framework, no build step. */
(function () {
  'use strict';

  var body = document.body;
  var view = body.getAttribute('data-view') || '';
  var projectID = body.getAttribute('data-project') || '';
  var panelHost = document.getElementById('panel-host');
  var backdrop = document.getElementById('panel-backdrop');

  function $(sel, root) { return (root || document).querySelector(sel); }
  function $all(sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); }

  /* ---------- auto-refresh while home cards are still loading ---------- */
  if (document.querySelector('[data-loading="1"]')) {
    setTimeout(function () { window.location.reload(); }, 2000);
  }

  /* ---------- confirmations ---------- */
  document.addEventListener('click', function (ev) {
    var el = ev.target.closest('[data-confirm]');
    if (el && !window.confirm(el.getAttribute('data-confirm'))) {
      ev.preventDefault();
      ev.stopPropagation();
    }
  });

  /* ---------- copy bead reference ---------- */
  function fallbackCopy(text) {
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-1000px';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = document.execCommand('copy'); } catch (e) {}
    document.body.removeChild(ta);
    return ok;
  }

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).catch(function () {
        if (!fallbackCopy(text)) throw new Error('copy failed');
      });
    }
    return fallbackCopy(text) ? Promise.resolve() : Promise.reject(new Error('copy failed'));
  }

  document.addEventListener('click', function (ev) {
    var btn = ev.target.closest('[data-copy]');
    if (!btn) return;
    ev.preventDefault();
    ev.stopPropagation();
    ev.stopImmediatePropagation();
    var text = btn.getAttribute('data-copy') || '';
    copyText(text).then(function () {
      btn.classList.add('copied');
      var prevTitle = btn.getAttribute('title');
      btn.setAttribute('title', 'Copied');
      clearTimeout(btn._copyTimer);
      btn._copyTimer = setTimeout(function () {
        btn.classList.remove('copied');
        if (prevTitle !== null) btn.setAttribute('title', prevTitle);
      }, 1400);
    }).catch(function () {
      /* Leave the icon unchanged when the clipboard is unavailable. */
    });
  });

  /* ---------- issue filters (partial swap) ---------- */
  var filterForm = $('[data-filter-form]');
  var issuesSeq = 0;
  var issuesAbort = null;

  function paramsFromForm(form, partial) {
    var fd = new FormData(form);
    var params = new URLSearchParams();
    fd.forEach(function (value, key) {
      value = String(value).trim();
      if (value !== '') params.set(key, value);
    });
    if (partial) params.set('partial', '1');
    return params;
  }

  function formURL() {
    var params = paramsFromForm(filterForm, false);
    return filterForm.getAttribute('action') + (params.toString() ? '?' + params.toString() : '');
  }

  // Keep the filter controls in step with the URL on Back/Forward so the next
  // edit or revision poll does not drop the restored filters.
  function syncFormFromURL() {
    if (!filterForm) return;
    var p = new URLSearchParams(window.location.search);
    $all('select, input', filterForm).forEach(function (el) {
      if (!el.name) return;
      if (el.type === 'checkbox') {
        el.checked = p.get(el.name) === (el.value || '1');
      } else if (el.type !== 'submit') {
        el.value = p.get(el.name) || '';
      }
    });
  }

  function loadIssues(url, push) {
    var target = document.getElementById('issues-results');
    if (!target) { window.location.href = url; return; }
    var u = new URL(url, window.location.origin);
    u.searchParams.set('partial', '1');
    if (issuesAbort) issuesAbort.abort();
    var ctrl = new AbortController();
    issuesAbort = ctrl;
    var seq = ++issuesSeq;
    fetch(u.toString(), { headers: { 'X-Requested-With': 'oriel' }, signal: ctrl.signal })
      .then(function (res) {
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.text();
      })
      .then(function (html) {
        if (seq !== issuesSeq) return;
        var cur = document.getElementById('issues-results');
        if (!cur) return;
        var holder = document.createElement('div');
        holder.innerHTML = html;
        var fresh = holder.firstElementChild;
        if (fresh) cur.replaceWith(fresh);
        if (push) {
          var clean = new URL(url, window.location.origin);
          clean.searchParams.delete('partial');
          history.pushState({ issues: true }, '', clean.pathname + clean.search);
        }
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') return;
        if (seq === issuesSeq) window.location.href = url;
      });
  }

  if (filterForm) {
    filterForm.addEventListener('submit', function (ev) {
      ev.preventDefault();
      loadIssues(formURL(), true);
    });
    filterForm.addEventListener('change', function (ev) {
      if (ev.target.type === 'search') return;
      loadIssues(formURL(), true);
    });
    var search = filterForm.querySelector('input[type="search"]');
    if (search) {
      var timer = null;
      search.addEventListener('input', function () {
        clearTimeout(timer);
        timer = setTimeout(function () { loadIssues(formURL(), true); }, 240);
      });
    }
  }

  /* ---------- issue panel ---------- */
  var panelSeq = 0;
  var panelAbort = null;

  function panelOpen() { return body.classList.contains('panel-open'); }

  function closePanel() {
    if (!panelHost) return;
    panelHost.innerHTML = '';
    if (backdrop) backdrop.hidden = true;
    body.classList.remove('panel-open');
  }

  function requestClosePanel() {
    if (history.state && history.state.panel) history.back(); else closePanel();
  }

  function panelCleanURL(u) {
    var tab = u.searchParams.get('tab');
    return u.pathname + (tab ? '?tab=' + encodeURIComponent(tab) : '');
  }

  function setPanel(html, url, push) {
    if (!panelHost) { window.location.href = url; return; }
    var wasOpen = panelOpen() || (history.state && history.state.panel);
    panelHost.innerHTML = html;
    if (backdrop) backdrop.hidden = false;
    body.classList.add('panel-open');
    if (push) {
      if (wasOpen) history.replaceState({ panel: true }, '', url);
      else history.pushState({ panel: true }, '', url);
    }
    var panel = $('.panel', panelHost);
    if (panel) panel.scrollTop = 0;
  }

  function openPanel(href, push) {
    var u = new URL(href, window.location.origin);
    u.searchParams.set('panel', '1');
    if (panelAbort) panelAbort.abort();
    var ctrl = new AbortController();
    panelAbort = ctrl;
    var seq = ++panelSeq;
    fetch(u.toString(), { headers: { 'X-Requested-With': 'oriel' }, signal: ctrl.signal })
      .then(function (res) {
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.text();
      })
      .then(function (html) {
        if (seq !== panelSeq) return;
        setPanel(html, panelCleanURL(u), push);
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') return;
        window.location.href = href;
      });
  }

  if (panelHost) {
    document.addEventListener('click', function (ev) {
      if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button !== 0) return;
      var link = ev.target.closest('a[data-panel-link]');
      if (link) {
        ev.preventDefault();
        openPanel(link.getAttribute('href'), true);
        return;
      }
      var row = ev.target.closest('tr.issue-row');
      if (row && !ev.target.closest('a')) {
        openPanel(row.getAttribute('data-href'), true);
        return;
      }
      var close = ev.target.closest('[data-panel-close]');
      if (close) {
        ev.preventDefault();
        requestClosePanel();
      }
    });
    if (backdrop) backdrop.addEventListener('click', requestClosePanel);
  }

  /* ---------- keyboard ---------- */
  document.addEventListener('keydown', function (ev) {
    var tag = (ev.target && ev.target.tagName || '').toLowerCase();
    var typing = tag === 'input' || tag === 'textarea' || tag === 'select' || ev.target.isContentEditable;
    if (ev.key === 'Escape' && panelOpen()) {
      requestClosePanel();
      return;
    }
    if (typing) return;
    if (panelOpen()) return;
    if (ev.key === '/' && !ev.metaKey && !ev.ctrlKey) {
      var s = document.getElementById('issue-search');
      if (s) { ev.preventDefault(); s.focus(); s.select(); }
      return;
    }
    if (view === 'issues' && (ev.key === 'j' || ev.key === 'k')) {
      var rows = $all('tr.issue-row');
      if (!rows.length) return;
      ev.preventDefault();
      var idx = rows.findIndex(function (r) { return r.classList.contains('kb-focus'); });
      if (idx === -1) idx = ev.key === 'j' ? 0 : rows.length - 1;
      else idx = Math.max(0, Math.min(rows.length - 1, idx + (ev.key === 'j' ? 1 : -1)));
      rows.forEach(function (r) { r.classList.remove('kb-focus'); });
      rows[idx].classList.add('kb-focus');
      rows[idx].scrollIntoView({ block: 'nearest' });
      return;
    }
    if (ev.key === 'Enter' && view === 'issues') {
      var focused = $('tr.issue-row.kb-focus');
      if (focused) {
        ev.preventDefault();
        if (panelHost) openPanel(focused.getAttribute('data-href'), true);
        else window.location.href = focused.getAttribute('data-href');
      }
    }
  });

  /* ---------- history / popstate ---------- */
  window.addEventListener('popstate', function () {
    if (view !== 'issues') return;
    var m = window.location.pathname.match(/\/issues\/[^\/]+$/);
    if (m && panelHost) {
      openPanel(window.location.pathname + window.location.search, false);
      return;
    }
    closePanel();
    syncFormFromURL();
    if (filterForm) loadIssues(window.location.pathname + window.location.search, false);
  });

  /* ---------- live revision polling ---------- */
  var liveViews = { issues: true, overview: true, board: true, epics: true };
  if (projectID && liveViews[view]) {
    var baseline = null;
    var inFlight = false;
    var poll = function () {
      if (document.hidden || inFlight || panelOpen()) return;
      inFlight = true;
      fetch('/api/projects/' + encodeURIComponent(projectID) + '/revision', { cache: 'no-store' })
        .then(function (res) { return res.ok ? res.json() : null; })
        .then(function (data) {
          inFlight = false;
          if (!data || !data.revision) return;
          if (baseline === null) { baseline = data.revision; return; }
          if (data.revision === baseline) return;
          baseline = data.revision;
          if (view === 'issues') {
            var url = filterForm ? formURL() : window.location.pathname + window.location.search;
            loadIssues(url, false);
          } else {
            window.location.reload();
          }
        })
        .catch(function () { inFlight = false; });
    };
    poll();
    setInterval(poll, 3000);
    document.addEventListener('visibilitychange', function () { if (!document.hidden) poll(); });
    window.__orielBumpRevision = function () { baseline = null; };
  }

  /* ---------- dependency graph pan/zoom ---------- */
  var svg = document.getElementById('dep-graph');
  if (svg) {
    var wrap = document.getElementById('graph-wrap');
    var W = parseFloat(svg.getAttribute('data-w')) || 1000;
    var H = parseFloat(svg.getAttribute('data-h')) || 600;
    var vb = { x: 0, y: 0, w: W, h: H };
    var apply = function () { svg.setAttribute('viewBox', vb.x + ' ' + vb.y + ' ' + vb.w + ' ' + vb.h); };
    apply();
    var dragging = false, moved = false, startX = 0, startY = 0, startVX = 0, startVY = 0;
    var toSvg = function (clientX, clientY) {
      var r = svg.getBoundingClientRect();
      // account for preserveAspectRatio meet
      var scale = Math.min(r.width / vb.w, r.height / vb.h);
      var offX = (r.width - vb.w * scale) / 2;
      var offY = (r.height - vb.h * scale) / 2;
      return { x: vb.x + (clientX - r.left - offX) / scale, y: vb.y + (clientY - r.top - offY) / scale, scale: scale, r: r };
    };
    wrap.addEventListener('wheel', function (ev) {
      ev.preventDefault();
      var p = toSvg(ev.clientX, ev.clientY);
      var factor = ev.deltaY > 0 ? 1.12 : 1 / 1.12;
      var nw = Math.max(120, Math.min(W * 4, vb.w * factor));
      var nh = nw * (H / W);
      vb.x = p.x - (p.x - vb.x) * (nw / vb.w);
      vb.y = p.y - (p.y - vb.y) * (nh / vb.h);
      vb.w = nw; vb.h = nh;
      apply();
    }, { passive: false });
    wrap.addEventListener('pointerdown', function (ev) {
      if (ev.button !== 0) return;
      dragging = true; moved = false;
      startX = ev.clientX; startY = ev.clientY; startVX = vb.x; startVY = vb.y;
      wrap.classList.add('dragging');
      if (wrap.setPointerCapture) { try { wrap.setPointerCapture(ev.pointerId); } catch (e) {} }
    });
    wrap.addEventListener('pointermove', function (ev) {
      if (!dragging) return;
      var dx = ev.clientX - startX, dy = ev.clientY - startY;
      if (Math.abs(dx) + Math.abs(dy) > 4) moved = true;
      var r = svg.getBoundingClientRect();
      var scale = Math.min(r.width / vb.w, r.height / vb.h);
      vb.x = startVX - dx / scale;
      vb.y = startVY - dy / scale;
      apply();
    });
    var endDrag = function () {
      if (!dragging) return;
      dragging = false;
      wrap.classList.remove('dragging');
    };
    wrap.addEventListener('pointerup', endDrag);
    wrap.addEventListener('pointercancel', endDrag);
    wrap.addEventListener('click', function (ev) {
      // Swallow the click that ends a drag; reset for the next gesture.
      if (moved) {
        ev.preventDefault();
        ev.stopPropagation();
        moved = false;
      }
    }, true);
    var fit = document.getElementById('graph-fit');
    if (fit) fit.addEventListener('click', function () { vb = { x: 0, y: 0, w: W, h: H }; apply(); });
  }
})();
