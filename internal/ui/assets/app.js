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

  /* ---------- background loading of page regions and panels ---------- */

  function activateAsync(root) {
    if (!root) return;
    var found = [];
    if (root.matches && root.matches('[data-async-src]')) found.push(root);
    $all('[data-async-src]', root).forEach(function (el) { found.push(el); });
    found.forEach(loadAsync);
  }

  function loadAsync(el) {
    if (!el || !el.isConnected || el.__orielLoading) return;
    var src = el.getAttribute('data-async-src');
    if (!src) return;
    el.__orielLoading = true;
    fetch(src, { headers: { 'X-Requested-With': 'oriel' }, cache: 'no-store' })
      .then(function (res) {
        if (!el.isConnected) return null;
        if (res.status === 202) {
          el.__orielLoading = false;
          el.__orielTries = (el.__orielTries || 0) + 1;
          clearTimeout(el.__orielRetry);
          // Poll quickly at first so a ~300ms bd read feels immediate, then
          // back off slightly if the machine is slow.
          var delay = Math.min(750, 150 * el.__orielTries);
          el.__orielRetry = setTimeout(function () {
            if (el.isConnected) loadAsync(el);
          }, delay);
          return null;
        }
        if (!res.ok) {
          return res.text().then(function (text) {
            throw new Error((text || '').trim() || ('HTTP ' + res.status));
          });
        }
        return res.text();
      })
      .then(function (html) {
        if (html === null || html === undefined || !el.isConnected) return;
        clearTimeout(el.__orielRetry);
        el.__orielTries = 0;
        var holder = document.createElement('div');
        holder.innerHTML = html;
        var fresh = holder.firstElementChild;
        if (!fresh) {
          el.__orielLoading = false;
          return;
        }
        el.replaceWith(fresh);
        initAfterSwap(fresh);
      })
      .catch(function (err) {
        el.__orielLoading = false;
        if (!el.isConnected) return;
        clearTimeout(el.__orielRetry);
        var box = el.querySelector('[data-loading-state="1"], .loading-state');
        if (box) {
          box.classList.add('loading-error');
          var title = box.querySelector('.empty-title');
          if (title) title.textContent = 'Could not load this view';
          var msg = box.querySelector('p.muted');
          if (msg) msg.textContent = (err && err.message) ? err.message : 'Request failed. Retrying…';
        }
        el.__orielRetry = setTimeout(function () {
          if (el.isConnected) loadAsync(el);
        }, 3000);
      });
  }

  function initAfterSwap(root) {
    initIssueFilters();
    initGraph();
    activateAsync(root || document);
    if (view === 'projects') startHomePolling();
  }

  /* ---------- home cards: poll in the background while loading ---------- */

  var homeTimer = null;
  var homeTries = 0;

  function startHomePolling() {
    var region = document.getElementById('home-cards');
    if (!region) return;
    var loading = !!region.querySelector('[data-loading="1"]');
    var errored = !!region.querySelector('[data-card-error="1"]');
    if (!loading && !errored) {
      homeTries = 0;
      return;
    }
    var delay = loading ? Math.min(750, 150 + 150 * homeTries) : 4000;
    clearTimeout(homeTimer);
    homeTimer = setTimeout(function () {
      homeTries++;
      fetch('/?fragment=cards', { headers: { 'X-Requested-With': 'oriel' }, cache: 'no-store' })
        .then(function (res) {
          if (!res.ok) throw new Error('HTTP ' + res.status);
          return res.text();
        })
        .then(function (html) {
          var holder = document.createElement('div');
          holder.innerHTML = html;
          var fresh = holder.firstElementChild;
          var cur = document.getElementById('home-cards');
          if (!fresh || !cur) return;
          cur.replaceWith(fresh);
          initAfterSwap(fresh);
          startHomePolling();
        })
        .catch(function () {
          clearTimeout(homeTimer);
          homeTimer = setTimeout(startHomePolling, 3000);
        });
    }, delay);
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
  var filterForm = null;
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
    if (!filterForm) return window.location.pathname + window.location.search;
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

  function initIssueFilters() {
    var form = $('[data-filter-form]');
    filterForm = form;
    if (!form || form.__orielBound) return;
    form.__orielBound = true;
    form.addEventListener('submit', function (ev) {
      ev.preventDefault();
      loadIssues(formURL(), true);
    });
    form.addEventListener('change', function (ev) {
      if (ev.target.type === 'search') return;
      loadIssues(formURL(), true);
    });
    var search = form.querySelector('input[type="search"]');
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
    activateAsync(panelHost);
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

  function refreshMainRegion() {
    var cur = document.getElementById('page-content');
    if (!cur) return;
    var u = new URL(window.location.href);
    u.searchParams.set('fragment', '1');
    fetch(u.pathname + u.search, { headers: { 'X-Requested-With': 'oriel' }, cache: 'no-store' })
      .then(function (res) {
        if (res.status === 202) return null;
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.text();
      })
      .then(function (html) {
        if (!html) return;
        var holder = document.createElement('div');
        holder.innerHTML = html;
        var fresh = holder.firstElementChild;
        var current = document.getElementById('page-content');
        if (!fresh || !current) return;
        current.replaceWith(fresh);
        initAfterSwap(fresh);
      })
      .catch(function () {});
  }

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
            refreshMainRegion();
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
  function initGraph() {
    var svg = document.getElementById('dep-graph');
    if (!svg || svg.__orielGraphBound) return;
    svg.__orielGraphBound = true;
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
      // Trackpads emit many small deltaY events, while mouse wheels emit one
      // large notch. Scale exponentially so both feel proportional.
      var delta = ev.deltaY;
      if (ev.deltaMode === 1) delta *= 16;
      else if (ev.deltaMode === 2) delta *= 400;
      delta = Math.max(-200, Math.min(200, delta));
      var factor = Math.exp(delta * 0.0015);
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
    });
    wrap.addEventListener('pointermove', function (ev) {
      if (!dragging) return;
      var dx = ev.clientX - startX, dy = ev.clientY - startY;
      if (!moved) {
        if (Math.abs(dx) + Math.abs(dy) <= 4) return;
        moved = true;
        // Capture only once a real drag starts so a plain click still hits
        // the node link and navigates to the issue.
        if (wrap.setPointerCapture) { try { wrap.setPointerCapture(ev.pointerId); } catch (e) {} }
      }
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

    // Hovering a node lights up the trail through its parents (blockers).
    var outEdges = {};
    var edgeEls = Array.prototype.slice.call(svg.querySelectorAll('.graph-edges .edge'));
    edgeEls.forEach(function (el) {
      var from = el.getAttribute('data-from');
      var to = el.getAttribute('data-to');
      if (!from || !to) return;
      (outEdges[from] = outEdges[from] || []).push({ to: to, el: el });
    });
    var nodeLinks = Array.prototype.slice.call(svg.querySelectorAll('.gnode-link'));
    var trailNodes = {};
    var trailEdges = [];
    var clearTrail = function () {
      svg.classList.remove('trail-hover');
      nodeLinks.forEach(function (a) { a.classList.remove('trail-hl'); });
      trailEdges.forEach(function (el) { el.classList.remove('trail-hl'); });
      trailNodes = {};
      trailEdges = [];
    };
    var showTrail = function (id) {
      clearTrail();
      if (!id) return;
      var stack = [id];
      trailNodes[id] = true;
      while (stack.length) {
        var cur = stack.pop();
        var list = outEdges[cur] || [];
        for (var i = 0; i < list.length; i++) {
          if (!trailNodes[list[i].to]) {
            trailNodes[list[i].to] = true;
            stack.push(list[i].to);
          }
        }
      }
      nodeLinks.forEach(function (a) {
        if (trailNodes[a.getAttribute('data-id')]) a.classList.add('trail-hl');
      });
      edgeEls.forEach(function (el) {
        var from = el.getAttribute('data-from');
        var to = el.getAttribute('data-to');
        if (trailNodes[from] && trailNodes[to]) {
          el.classList.add('trail-hl');
          trailEdges.push(el);
        }
      });
      svg.classList.add('trail-hover');
    };
    nodeLinks.forEach(function (link) {
      var id = link.getAttribute('data-id');
      link.addEventListener('mouseenter', function () { showTrail(id); });
      link.addEventListener('mouseleave', clearTrail);
      link.addEventListener('focus', function () { showTrail(id); });
      link.addEventListener('blur', clearTrail);
    });
  }

  /* ---------- boot ---------- */
  initIssueFilters();
  initGraph();
  activateAsync(document);
  if (view === 'projects') startHomePolling();
})();
