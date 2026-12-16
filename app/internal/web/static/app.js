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

  // Red lightning in the background: a branching bolt and a red glow every
  // 8–25 s. On by default (off with prefers-reduced-motion); the topbar button
  // switches it and the choice is kept like the theme. At most two flashes per
  // strike, so it stays well under the 3-flashes-per-second limit.
  (function () {
    var btn = document.getElementById('storm-toggle');
    if (!btn) return;
    var reduced = window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches;
    function get() {
      try { var v = localStorage.getItem('storm'); if (v === 'on' || v === 'off') return v === 'on'; } catch (e) { /* ignore */ }
      return !reduced;
    }
    var canvas, ctx, flash, timer = 0, raf = 0, on = false;
    function size() {
      if (!canvas) return;
      var d = Math.min(window.devicePixelRatio || 1, 2);
      canvas.width = Math.round(innerWidth * d); canvas.height = Math.round(innerHeight * d);
      ctx.setTransform(d, 0, 0, d, 0, 0);
    }
    function ensure() {
      if (canvas) return;
      canvas = document.createElement('canvas');
      canvas.className = 'storm';
      canvas.setAttribute('aria-hidden', 'true');
      document.body.insertBefore(canvas, document.body.firstChild);
      // a faint red veil over the whole page, so a strike shows on the cards too
      flash = document.createElement('div');
      flash.className = 'storm-flash';
      flash.setAttribute('aria-hidden', 'true');
      document.body.appendChild(flash);
      ctx = canvas.getContext('2d');
      size();
      window.addEventListener('resize', size);
    }
    function rnd(a, b) { return a + Math.random() * (b - a); }
    // jagged path from (x, y) downwards, with side branches
    function bolt(x, y, len, angle, width, depth, out) {
      var pts = [[x, y]], steps = Math.max(6, Math.round(len / 18));
      for (var i = 0; i < steps; i++) {
        angle += rnd(-0.45, 0.45);
        angle = Math.max(Math.PI * 0.2, Math.min(Math.PI * 0.8, angle));
        var seg = len / steps * rnd(0.6, 1.4);
        x += Math.cos(angle) * seg; y += Math.sin(angle) * seg;
        pts.push([x, y]);
        if (depth < 2 && Math.random() < 0.12) {
          bolt(x, y, len * rnd(0.25, 0.5), angle + (Math.random() < 0.5 ? -1 : 1) * rnd(0.4, 0.9), width * 0.55, depth + 1, out);
        }
      }
      out.push({ pts: pts, w: width });
      return out;
    }
    function draw(paths, glowX, a) {
      var w = innerWidth, h = innerHeight;
      ctx.clearRect(0, 0, w, h);
      flash.style.opacity = a > 0 ? String(a) : '0';
      if (a <= 0) return;
      var g = ctx.createRadialGradient(glowX, h * 0.15, 0, glowX, h * 0.15, Math.max(w, h) * 0.9);
      g.addColorStop(0, 'rgba(255,40,50,' + (0.32 * a) + ')');
      g.addColorStop(0.5, 'rgba(160,0,20,' + (0.14 * a) + ')');
      g.addColorStop(1, 'rgba(60,0,10,0)');
      ctx.fillStyle = g; ctx.fillRect(0, 0, w, h);
      ctx.lineCap = 'round'; ctx.lineJoin = 'round';
      paths.forEach(function (p) {
        ctx.beginPath();
        ctx.moveTo(p.pts[0][0], p.pts[0][1]);
        for (var i = 1; i < p.pts.length; i++) ctx.lineTo(p.pts[i][0], p.pts[i][1]);
        ctx.shadowColor = 'rgba(255,30,40,' + a + ')'; ctx.shadowBlur = 24;
        ctx.strokeStyle = 'rgba(255,60,60,' + (0.85 * a) + ')'; ctx.lineWidth = p.w * 2.2; ctx.stroke();
        ctx.shadowBlur = 0;
        ctx.strokeStyle = 'rgba(255,225,225,' + a + ')'; ctx.lineWidth = Math.max(1, p.w * 0.7); ctx.stroke();
      });
    }
    function strike() {
      if (!on || document.hidden) return schedule();
      var w = innerWidth, h = innerHeight, x = rnd(w * 0.1, w * 0.9);
      var paths = bolt(x, -10, h * rnd(0.55, 0.95), Math.PI / 2 + rnd(-0.3, 0.3), rnd(2, 3.5), 0, []);
      var t0 = performance.now();
      // flash, dip, second flash, fade out (~900 ms)
      function frame(t) {
        var e = t - t0, a;
        if (e < 70) a = 1;
        else if (e < 150) a = 0.15;
        else if (e < 230) a = 0.9;
        else a = Math.max(0, 0.9 * (1 - (e - 230) / 650));
        draw(paths, x, on ? a : 0);
        if (on && a > 0) raf = requestAnimationFrame(frame); else { draw(paths, x, 0); schedule(); }
      }
      raf = requestAnimationFrame(frame);
    }
    function schedule() {
      clearTimeout(timer);
      if (on) timer = setTimeout(strike, rnd(8000, 25000));
    }
    function apply(v) {
      on = v;
      document.documentElement.classList.toggle('storm-off', !v);
      btn.setAttribute('aria-pressed', v ? 'true' : 'false');
      var label = 'Pioruny w tle: ' + (v ? 'włączone' : 'wyłączone');
      btn.setAttribute('aria-label', label + (v ? ' (wyłącz)' : ' (włącz)'));
      btn.setAttribute('title', label);
      cancelAnimationFrame(raf); clearTimeout(timer);
      if (v) { ensure(); timer = setTimeout(strike, 1500); } else if (canvas) { ctx.clearRect(0, 0, innerWidth, innerHeight); flash.style.opacity = '0'; }
    }
    apply(get());
    btn.addEventListener('click', function () {
      var next = !on;
      try { localStorage.setItem('storm', next ? 'on' : 'off'); } catch (e) { /* ignore */ }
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
      level.value = sel || extra || RANDOM;
    }
    // saved lists only: our own server answers, the service is not asked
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
          say(levels.length ? '' : 'Poziomy tego parkingu nie są jeszcze znane. Kliknij „Pobierz parkingi i poziomy z serwisu”.');
        })
        .catch(function () {
          if (id !== seq) return;
          fill([], keep);
          say('Nie udało się wczytać poziomów.');
        });
    }
    // The only place that makes the server ask the service for these lists.
    var btn = document.getElementById('refresh-service');
    var rnote = document.getElementById('refresh-note');
    if (btn) btn.addEventListener('click', function (e) {
      e.preventDefault();
      var keep = level.value, id = ++seq;
      btn.disabled = true;
      rnote.textContent = 'Pobieram z serwisu…';
      fetch('/settings/refresh', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Accept': 'application/json', 'Content-Type': 'application/x-www-form-urlencoded' },
        body: 'parking_id=' + encodeURIComponent(parking.value)
      })
        .then(function (r) {
          if (r.redirected || !r.ok) throw new Error('refresh');
          return r.json();
        })
        .then(function (data) {
          if (id !== seq) return;
          while (parking.firstChild) parking.removeChild(parking.firstChild);
          (data.parkings || []).forEach(function (p) {
            var o = document.createElement('option');
            o.value = p.id; o.textContent = p.label; o.selected = p.selected;
            parking.appendChild(o);
          });
          var levels = data.levels || [];
          fill(levels, keep);
          rnote.textContent = 'Pobrano parkingi (' + (data.parkings || []).filter(function (p) { return p.id; }).length + ') i poziomy (' + levels.length + ').';
          say(levels.length || !parking.value ? '' : 'Brak wolnych miejsc, więc serwis nie podał poziomów.');
        })
        .catch(function () { rnote.textContent = 'Nie udało się pobrać z serwisu. Spróbuj ponownie albo uruchom „Sprawdź konfigurację”.'; })
        .then(function () { btn.disabled = false; });
    });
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

  // Activity tabs: "Ostatnie rezerwacje" / "Logi". Without JS both lists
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
