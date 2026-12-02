(function () {
  'use strict';
  // Applied before first paint (script is loaded in <head> without defer).
  try {
    var saved = localStorage.getItem('theme');
    if (saved === 'light' || saved === 'dark') document.documentElement.setAttribute('data-theme', saved);
  } catch (e) { /* ignore */ }
  function init() {
  document.addEventListener('click', function (e) {
    var el = e.target.closest ? e.target.closest('[data-dismiss]') : null;
    var toast = el && el.closest('.toast');
    if (toast) toast.remove();
  });

  document.addEventListener('submit', function (e) {
    var msg = e.target.getAttribute && e.target.getAttribute('data-confirm');
    if (msg && !window.confirm(msg)) e.preventDefault();
  });

  // Auto-dismiss the flash toast.
  var first = document.querySelector('.toast');
  if (first) setTimeout(function () { if (first.parentNode) first.remove(); }, parseInt(first.getAttribute('data-autohide') || '6000', 10));
  if (location.search.indexOf('msg=') !== -1 && window.history && history.replaceState) {
    history.replaceState(null, '', location.pathname);
  }

  // Theme toggle: system -> light -> dark.
  (function () {
    var btn = document.getElementById('theme-toggle');
    if (!btn) return;
    var ORDER = ['system', 'light', 'dark'];
    var NAMES = { system: 'systemowy', light: 'jasny', dark: 'ciemny' };
    function get() { try { var t = localStorage.getItem('theme'); return t === 'light' || t === 'dark' ? t : 'system'; } catch (e) { return 'system'; } }
    function apply(t) {
      var root = document.documentElement;
      if (t === 'system') root.removeAttribute('data-theme'); else root.setAttribute('data-theme', t);
      var label = 'Motyw: ' + NAMES[t];
      btn.setAttribute('aria-label', label + ' (zmień)');
      btn.setAttribute('title', label);
    }
    apply(get());
    btn.addEventListener('click', function () {
      var next = ORDER[(ORDER.indexOf(get()) + 1) % ORDER.length];
      try { if (next === 'system') localStorage.removeItem('theme'); else localStorage.setItem('theme', next); } catch (e) { /* ignore */ }
      apply(next);
    });
  })();

  // Level control: the options come from the chosen parking (/settings/levels).
  (function () {
    var parking = document.getElementById('parking_id');
    var level = document.getElementById('level');
    var note = document.getElementById('level-note');
    if (!parking || !level || !parking.getAttribute('data-levels-url')) return;
    var url = parking.getAttribute('data-levels-url');
    var seq = 0;
    // model.LevelServiceRandom / LevelServiceRandomLabel
    var RANDOM = level.getAttribute('data-random') || '@losowe';
    var RANDOM_LABEL = level.getAttribute('data-random-label') || 'losowe miejsce z serwisu (jak w aplikacji)';
    function say(text) { if (text) { note.textContent = text; note.hidden = false; } else { note.textContent = ''; note.hidden = true; } }
    // Mirrors levelOptions in parkings.go: an exact match wins, then a unique
    // case-insensitive substring match; otherwise one labelled extra option.
    function fill(levels, keep) {
      while (level.firstChild) level.removeChild(level.firstChild);
      function add(value, label) {
        var o = document.createElement('option');
        o.value = value; o.textContent = label;
        level.appendChild(o);
      }
      add('', 'dowolny');
      add(RANDOM, RANDOM_LABEL);
      keep = (keep || '').trim();
      var sel = '', extra = '';
      if (keep === RANDOM) sel = RANDOM;
      else if (keep) {
        if (!levels.length) extra = keep;
        else if (levels.indexOf(keep) !== -1) sel = keep;
        else {
          var hits = levels.filter(function (l) { return l.toLowerCase().indexOf(keep.toLowerCase()) !== -1; });
          if (hits.length === 1) sel = hits[0]; else extra = keep;
        }
      }
      levels.forEach(function (l) { add(l, l); });
      if (extra) add(extra, levels.length ? extra + ' (zapisany, nie występuje na parkingu)' : extra);
      level.value = sel || extra || '';
    }
    function load(keep) {
      var id = ++seq;
      if (!/^[0-9a-fA-F-]{36}$/.test(parking.value)) { fill([], keep); say(''); return; }
      fetch(url + '?parking=' + encodeURIComponent(parking.value), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
        .then(function (r) {
          if (r.redirected || !r.ok) throw new Error('levels');
          return r.json();
        })
        .then(function (data) {
          if (id !== seq) return;
          var levels = (data && data.levels) || [];
          fill(levels, keep);
          say(levels.length ? '' : 'Poziomy niedostępne — brak wolnych miejsc do sprawdzenia; ' + (keep ? 'zachowano zapisany poziom.' : 'zostanie użyty dowolny poziom.'));
        })
        .catch(function () {
          if (id !== seq) return;
          fill([], keep);
          say('Nie udało się pobrać poziomów parkingu.');
        });
    }
    parking.addEventListener('change', function () { load(''); });
    load(level.getAttribute('data-current') || '');
  })();

  // Monitor cadence: add/remove window rows and preview the next checks. Mirrors
  // cadence.Plan (Go): with windows checks run only inside them (first match wins),
  // jitter, 10 s floor, a wait cut at the next window boundary.
  (function () {
    var out = document.getElementById('mon-preview');
    var every = document.getElementById('mon_every');
    var jitter = document.getElementById('mon_jitter');
    var box = document.querySelector('.mon-windows');
    if (!out || !every || !jitter || !box) return;
    var add = box.querySelector('.win-add');
    var max = parseInt(box.getAttribute('data-max'), 10) || 6;
    var hmRe = /^([01][0-9]|2[0-3]):[0-5][0-9]$/;
    function rows() { return Array.prototype.slice.call(box.querySelectorAll('.win-row')); }
    function blank(r) { return Array.prototype.every.call(r.querySelectorAll('input'), function (i) { return i.value.trim() === ''; }); }
    function syncAdd() {
      var rs = rows();
      add.hidden = rs.length >= max || rs.some(blank);
    }
    add.addEventListener('click', function () {
      var rs = rows(), r = rs[rs.length - 1].cloneNode(true);
      r.querySelectorAll('input').forEach(function (i) { i.value = ''; });
      rs[rs.length - 1].after(r);
      syncAdd(); update();
      r.querySelector('input').focus();
    });
    box.addEventListener('click', function (e) {
      var b = e.target.closest('.win-del');
      if (!b) return;
      var r = b.closest('.win-row');
      if (rows().length > 1) r.remove(); else r.querySelectorAll('input').forEach(function (i) { i.value = ''; });
      syncAdd(); update();
    });
    function int(v, def) { v = v.trim(); if (v === '') return def; return /^[0-9]+$/.test(v) ? parseInt(v, 10) : NaN; }
    function rateOK(e, j) { return e >= 10 && e <= 3600 && j >= 0 && j <= 50; }
    function mins(hm) { return +hm.slice(0, 2) * 60 + +hm.slice(3); }
    function plan() {
      var p = { every: int(every.value, NaN), jitter: int(jitter.value, 0), windows: [] };
      if (!rateOK(p.every, p.jitter)) return 'Interwał: od 10 do 3600 s, rozrzut: od 0 do 50%.';
      var err = '';
      rows().forEach(function (r, i) {
        if (err || blank(r)) return;
        var v = r.querySelectorAll('input');
        var w = { from: v[0].value.trim(), to: v[1].value.trim(), every: int(v[2].value, NaN), jitter: int(v[3].value, 0) };
        if (!hmRe.test(w.from) || !hmRe.test(w.to) || w.from === w.to) { err = 'Okno ' + (i + 1) + ': godziny w formacie GG:MM, początek różny od końca.'; return; }
        if (!rateOK(w.every, w.jitter)) { err = 'Okno ' + (i + 1) + ': co ile od 10 do 3600 s, rozrzut od 0 do 50%.'; return; }
        p.windows.push(w);
      });
      return err || p;
    }
    function inWin(w, m) { var f = mins(w.from), t = mins(w.to); return f < t ? (m >= f && m < t) : (m >= f || m < t); }
    function active(p, sec) {
      var m = Math.floor(sec / 60) % 1440;
      for (var i = 0; i < p.windows.length; i++) if (inWin(p.windows[i], m)) return p.windows[i];
      return null;
    }
    // seconds from sec to the next window start or end
    function toBoundary(p, sec) {
      var best = Infinity;
      p.windows.forEach(function (x) {
        [x.from, x.to].forEach(function (hm) {
          var gap = (mins(hm) * 60 - sec % 86400 + 86400) % 86400 || 86400;
          if (gap < best) best = gap;
        });
      });
      return best;
    }
    // the next moment a check runs at or after sec
    function nextCheck(p, sec) {
      if (!p.windows.length || active(p, sec)) return sec;
      return sec + toBoundary(p, sec);
    }
    function next(p, sec) {
      var w = active(p, sec), e = w ? w.every : p.every, j = w ? w.jitter : p.jitter;
      var d = Math.max(10, Math.round(e * (1 + j / 100 * (2 * Math.random() - 1))));
      p.windows.forEach(function (x) {
        [x.from, x.to].forEach(function (hm) {
          var b = mins(hm) * 60, cur = sec % 86400, gap = (b - cur + 86400) % 86400 || 86400;
          if (gap < d) d = Math.max(1, gap);
        });
      });
      return d;
    }
    function hms(sec) {
      sec = ((sec % 86400) + 86400) % 86400;
      var f = function (n) { return ('0' + n).slice(-2); };
      return f(Math.floor(sec / 3600)) + ':' + f(Math.floor(sec / 60) % 60) + ':' + f(sec % 60);
    }
    var n0 = (out.getAttribute('data-now') || '00:00:00').split(':');
    var start = +n0[0] * 3600 + +n0[1] * 60 + +n0[2];
    function update() {
      var p = plan();
      if (typeof p === 'string') { out.textContent = p; return; }
      var w = active(p, start), now = hms(start).slice(0, 5), txt;
      if (!p.windows.length) txt = 'Bez okien: sprawdzanie przez całą dobę co ~' + p.every + ' s' + (p.jitter ? ' ±' + p.jitter + '%' : '') + '.';
      else if (w) txt = 'Teraz (' + now + ') trwa okno ' + w.from + '–' + w.to + ': co ~' + w.every + ' s' + (w.jitter ? ' ±' + w.jitter + '%' : '') + '.';
      else txt = 'Teraz (' + now + ') jest poza oknami: monitor nie sprawdza.';
      txt += ' Przykładowe kolejne sprawdzenia: ';
      var t = nextCheck(p, start), ts = [];
      function label(x) { return hms(x) + (Math.floor(x / 86400) > Math.floor(start / 86400) ? ' (jutro)' : ''); }
      if (t !== start) ts.push(label(t));
      while (ts.length < 5) { t = nextCheck(p, t + next(p, t)); ts.push(label(t)); }
      out.textContent = txt + ts.join(', ') + '. Sprawdzanie działa tylko, gdy jest jakiś monitorowany dzień.';
    }
    box.addEventListener('input', function () { syncAdd(); update(); });
    [every, jitter].forEach(function (el) { el.addEventListener('input', update); });
    syncAdd();
    update();
  })();

  // Reservation range preview: which day the next release would book.
  (function () {
    var out = document.getElementById('ahead-preview');
    var ahead = document.getElementById('ahead_days');
    var rel = document.getElementById('release_time');
    if (!out || !ahead || !rel) return;
    var form = ahead.form;
    var wd = ['Nd', 'Pn', 'Wt', 'Śr', 'Cz', 'Pt', 'So'];
    var p = (out.getAttribute('data-today') || '').split('-');
    var nowHM = out.getAttribute('data-now') || '';
    if (p.length !== 3) return;
    // UTC dates: the server's Warsaw "today" shifted by whole days, no DST issues.
    function day(offset) { return new Date(Date.UTC(+p[0], +p[1] - 1, +p[2] + offset)); }
    function fmt(d) {
      return wd[d.getUTCDay()] + ' ' + ('0' + d.getUTCDate()).slice(-2) + '.' + ('0' + (d.getUTCMonth() + 1)).slice(-2) + '.' + d.getUTCFullYear();
    }
    function iso(d) { return (d.getUTCDay() + 6) % 7 + 1; } // 1 = Mon ... 7 = Sun
    function update() {
      var n = parseInt(ahead.value, 10);
      var t = rel.value.trim();
      if (!/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(t)) { out.textContent = 'Wpisz godzinę otwarcia w formacie GG:MM, by zobaczyć podgląd.'; return; }
      if (!(n >= 1 && n <= 90) || String(n) !== ahead.value.trim()) { out.textContent = 'Zasięg: liczba dni od 1 do 90.'; return; }
      var start = nowHM < t ? 0 : 1;
      var runDay = day(start), target = day(start + n);
      var txt = 'Najbliższe uruchomienie: ' + fmt(runDay) + ' o ' + t + ' → rezerwacja na ' + fmt(target) + '.';
      var box = form && form.querySelector('input[name="day"][value="' + iso(target) + '"]');
      if (box && !box.checked) {
        // find the first run whose target weekday is selected
        for (var i = 1; i < 7; i++) {
          var tg = day(start + i + n), b = form.querySelector('input[name="day"][value="' + iso(tg) + '"]');
          if (b && b.checked) { txt += ' Ten dzień tygodnia nie jest zaznaczony, więc pierwsza rezerwacja: ' + fmt(day(start + i)) + ' o ' + t + ' → ' + fmt(tg) + '.'; break; }
        }
        if (i === 7) txt += ' Żaden dzień tygodnia nie jest zaznaczony.';
      }
      out.textContent = txt;
    }
    [ahead, rel].forEach(function (el) { el.addEventListener('input', update); });
    if (form) form.addEventListener('change', update);
    update();
  })();

  // Live configuration check: POST /check/stream returns NDJSON progress lines.
  (function () {
    var form = document.getElementById('check-form');
    var live = document.getElementById('check-live');
    var msg = document.getElementById('check-msg');
    if (!form || !live || !window.fetch || !window.TextDecoder) return;
    var btn = form.querySelector('button');
    var rows = live.querySelectorAll('li');
    var timer = null, started = 0, current = -1;
    var ICON = { pending: '·', running: '', ok: '✓', fail: '✗', skipped: '–' };
    function setRow(i, state, detail, help) {
      var li = rows[i];
      if (!li) return;
      li.setAttribute('data-state', state);
      li.querySelector('.st-ic').textContent = ICON[state] || '';
      var d = li.querySelector('.st-detail');
      if (detail != null) d.textContent = detail;
      var old = li.querySelector('a.st-help');
      if (old) old.remove();
      if (help && state === 'fail') {
        var a = document.createElement('a');
        a.className = 'st-help'; a.href = help; a.textContent = 'Zobacz, jak to naprawić';
        li.appendChild(a);
      }
    }
    function say(text, err) {
      msg.textContent = text; msg.hidden = !text;
      msg.className = err ? 'alert err' : 'muted';
    }
    function tickElapsed() {
      if (current < 0) return;
      var sec = Math.floor((Date.now() - started) / 1000);
      var d = rows[current] && rows[current].querySelector('.st-detail');
      if (d) d.textContent = 'Sprawdzam… ' + sec + ' s';
    }
    function stop() {
      if (timer) { clearInterval(timer); timer = null; }
      current = -1; btn.disabled = false; btn.removeAttribute('aria-busy');
    }
    function handle(o) {
      if (o.done) {
        stop();
        say(o.allOk ? 'Konfiguracja poprawna.' : 'Kontrola wykryła problem – popraw ustawienia i sprawdź ponownie.', !o.allOk);
        btn.textContent = 'Sprawdź ponownie';
        return;
      }
      if (o.state === 'running') {
        current = o.i; started = Date.now(); setRow(o.i, 'running', 'Sprawdzam… 0 s');
      } else {
        if (current === o.i) current = -1;
        setRow(o.i, o.state, o.detail || '', o.help || '');
      }
    }
    form.addEventListener('submit', function (e) {
      e.preventDefault();
      if (btn.disabled) return;
      var old = document.querySelectorAll('ul.check-steps:not(.live)');
      for (var k = 0; k < old.length; k++) old[k].hidden = true;
      live.hidden = false; say('');
      for (var i = 0; i < rows.length; i++) setRow(i, 'pending', 'oczekuje');
      btn.disabled = true; btn.setAttribute('aria-busy', 'true');
      timer = setInterval(tickElapsed, 1000);
      var finished = false;
      fetch(live.getAttribute('data-stream'), { method: 'POST', credentials: 'same-origin', headers: { 'Accept': 'application/x-ndjson' } })
        .then(function (r) {
          if (r.redirected || !r.ok || !r.body) throw new Error('http ' + r.status);
          var reader = r.body.getReader(), dec = new TextDecoder(), buf = '';
          function lines(final) {
            var parts = buf.split('\n');
            buf = final ? '' : parts.pop();
            parts.forEach(function (ln) {
              if (!ln.trim()) return;
              var o; try { o = JSON.parse(ln); } catch (x) { return; }
              if (o.done) finished = true;
              handle(o);
            });
          }
          function pump() {
            return reader.read().then(function (res) {
              if (res.done) { buf += dec.decode(); lines(true); return; }
              buf += dec.decode(res.value, { stream: true });
              lines(false);
              return pump();
            });
          }
          return pump();
        })
        .then(function () { if (!finished) throw new Error('interrupted'); })
        .catch(function () {
          stop();
          say('Nie udało się wykonać kontroli: połączenie z serwerem zostało przerwane. Spróbuj ponownie.', true);
        });
    });
  })();

  // Live countdown.
  function tick() {
    var els = document.querySelectorAll('[data-countdown]');
    for (var i = 0; i < els.length; i++) {
      var ts = Date.parse(els[i].getAttribute('data-countdown'));
      if (isNaN(ts)) continue;
      var mins = Math.max(0, Math.floor((ts - Date.now()) / 60000));
      var d = Math.floor(mins / 1440), h = Math.floor(mins % 1440 / 60), m = mins % 60;
      els[i].textContent = mins < 1 ? 'mniej niż minutę' : (d ? d + ' d ' : '') + (d || h ? h + ' h ' : '') + m + ' min';
    }
  }
  tick();
  setInterval(tick, 30000);

  // Activity tabs: "Ostatnie rezerwacje" / "Logi monitora". Without JS both lists
  // show one under the other. The choice survives the auto-refresh and reloads.
  function applyTabs() {
    var sec = document.getElementById('activity');
    if (!sec) return;
    var tabs = sec.querySelector('.tabs');
    if (!tabs) return;
    var cur = 'tasks';
    try { cur = sessionStorage.getItem('sk-tab') || 'tasks'; } catch (e) { /* private mode */ }
    tabs.hidden = false;
    sec.classList.add('has-tabs');
    tabs.querySelectorAll('[data-tab]').forEach(function (b) {
      var on = b.getAttribute('data-tab') === cur;
      b.setAttribute('aria-selected', on ? 'true' : 'false');
      b.tabIndex = on ? 0 : -1;
      var panel = document.getElementById(b.getAttribute('aria-controls'));
      if (panel) panel.hidden = !on;
    });
  }
  document.addEventListener('click', function (e) {
    var b = e.target.closest ? e.target.closest('#activity [data-tab]') : null;
    if (!b) return;
    try { sessionStorage.setItem('sk-tab', b.getAttribute('data-tab')); } catch (err) { /* ignore */ }
    applyTabs();
  });
  applyTabs();

  // Auto-refresh of the dashboard sections.
  var IDS = ['kpis', 'calendar', 'activity'];
  var busy = false;
  function formFocused() {
    var a = document.activeElement;
    return !!a && /^(INPUT|TEXTAREA|SELECT)$/.test(a.tagName);
  }
  function refresh() {
    if (busy || document.hidden || formFocused() || !document.getElementById('kpis')) return;
    busy = true;
    fetch(location.pathname + location.search, { credentials: 'same-origin', headers: { 'X-Requested-With': 'fetch' } })
      .then(function (r) {
        if (r.redirected || !r.ok) { throw new Error('skip'); }
        return r.text();
      })
      .then(function (html) {
        if (formFocused()) return;
        var doc = new DOMParser().parseFromString(html, 'text/html');
        IDS.forEach(function (id) {
          var fresh = doc.getElementById(id), cur = document.getElementById(id);
          if (fresh && cur) cur.replaceWith(document.importNode(fresh, true));
        });
        applyTabs();
        tick();
      })
      .catch(function () { /* keep the current view */ })
      .then(function () { busy = false; });
  }
  setInterval(refresh, 20000);

  // Calendar month navigation: swap only the calendar and keep the URL (?m=) in sync;
  // without JS the links reload the page at #calendar.
  function loadCalendar(href, push) {
    var url = href.split('#')[0];
    return fetch(url, { credentials: 'same-origin', headers: { 'X-Requested-With': 'fetch' } })
      .then(function (r) {
        if (r.redirected || !r.ok) { throw new Error('skip'); }
        return r.text();
      })
      .then(function (html) {
        var fresh = new DOMParser().parseFromString(html, 'text/html').getElementById('calendar');
        var cur = document.getElementById('calendar');
        if (!fresh || !cur) { throw new Error('skip'); }
        cur.replaceWith(document.importNode(fresh, true));
        if (push) { history.pushState({ cal: true }, '', url); }
      });
  }
  document.addEventListener('click', function (e) {
    var a = e.target.closest ? e.target.closest('a[data-cal-nav]') : null;
    if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    loadCalendar(a.getAttribute('href'), true).catch(function () { location.href = a.href; });
  });
  window.addEventListener('popstate', function () {
    loadCalendar(location.pathname + location.search, false).catch(function () { location.reload(); });
  });
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init); else init();
})();
