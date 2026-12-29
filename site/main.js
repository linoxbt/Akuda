// Everything that moves on the site, for both pages. The numbers and the output lines
// come from the recordings in evidence/ of https://github.com/linoxbt/Akuda.
{
  const $ = id => document.getElementById(id), $$ = (s, e = document) => [...e.querySelectorAll(s)];
  const root = document.documentElement, repo = 'https://github.com/linoxbt/Akuda/blob/main/evidence/phase-6/';
  const calm = matchMedia('(prefers-reduced-motion: reduce)');
  const ok = '<svg aria-hidden="true"><use href="#ok"/></svg>';
  let paused = false, color = {};

  // Colours for the canvases follow the theme.
  const readColors = () => { const s = getComputedStyle(root); for (const k of ['ink', 'soft', 'cell', 'row', 'safe', 'lost']) color[k] = s.getPropertyValue('--' + k).trim(); };
  readColors();
  $('theme').onclick = () => {
    const next = root.dataset.theme === 'dark' ? 'light' : 'dark';
    const set = () => { root.dataset.theme = next; readColors(); redraw(); };
    document.startViewTransition && !calm.matches ? document.startViewTransition(set) : set();
    try { localStorage.setItem('theme', next); } catch {}
  };

  // What comes into view rises once.
  const rise = new IntersectionObserver(es => es.forEach(e => { if (e.isIntersecting) { e.target.classList.add('in'); rise.unobserve(e.target); } }), { rootMargin: '0px 0px -8% 0px' });
  $$('.rv').forEach(e => rise.observe(e));

  // Copy buttons: data-copy holds the text, or the button copies the block it belongs to.
  for (const b of $$('[data-copy]')) b.onclick = async () => {
    const pre = b.closest('.box')?.querySelector('pre'), label = b.querySelector('span') || b;
    try { await navigator.clipboard.writeText(b.dataset.copy || pre.textContent); label.textContent = 'Copied'; }
    catch { label.textContent = 'Press Ctrl+C'; getSelection().selectAllChildren(pre || b); }
    clearTimeout(b.t); b.t = setTimeout(() => { label.textContent = 'Copy'; }, 1800);
  };

  // A scene is drawn while it is on the screen, and stands still when it is not.
  const scenes = [];
  const scene = (el, draw) => {
    const s = { el, draw, on: false, t: 0 };
    new IntersectionObserver(([e]) => { s.on = e.isIntersecting; wake(); }, { rootMargin: '40px' }).observe(el);
    if (el.tagName === 'CANVAS') new ResizeObserver(() => {
      const r = Math.min(2, devicePixelRatio || 1), w = Math.round(el.clientWidth * r), h = Math.round(el.clientHeight * r);
      if (w && (el.width !== w || el.height !== h)) { el.width = w; el.height = h; draw(s, 0); }
    }).observe(el);
    scenes.push(s);
    return s;
  };
  const redraw = () => scenes.forEach(s => s.draw(s, 0));
  let running = false, before = 0;
  const wake = () => { if (!running && !paused && !calm.matches && scenes.some(s => s.on)) { running = true; before = performance.now(); requestAnimationFrame(frame); } };
  const frame = now => {
    const dt = Math.min(60, now - before); before = now;
    for (const s of scenes) if (s.on) s.draw(s, dt);
    running = !paused && !calm.matches && scenes.some(s => s.on);
    if (running) requestAnimationFrame(frame);
  };
  const clamp = v => Math.min(1, Math.max(0, v)), out3 = v => 1 - (1 - clamp(v)) ** 3, io = v => (v = clamp(v), v < .5 ? 4 * v ** 3 : 1 - (2 - 2 * v) ** 3 / 2);
  const noise = i => { const v = Math.sin(i * 127.1 + 11.7) * 43758.5453; return v - Math.floor(v); };
  const block = (g, x, y, w, fill, alpha = 1, turn = 0) => {
    if (w < .3 || alpha <= .01) return;
    g.save(); g.globalAlpha = alpha; g.fillStyle = fill; g.translate(x, y); if (turn) g.rotate(turn);
    g.beginPath(); g.roundRect(-w / 2, -w / 2, w, w, w * .16); g.fill(); g.restore();
  };

  // The first screen: rows on a server, copies in a bucket. 120 squares for 9,699 rows.
  if ($('sim')) {
    const N = 120, COLS = 10, KEPT = N * 9325 / 9699, whole = Math.floor(KEPT);
    const LEN = [4300, 3900, 3700, 7200], cv = $('sim'), g = cv.getContext('2d'), buttons = $$('.stages button');
    const CMD = ['akuda create shop', 'akuda status shop', 'gcloud compute instances delete', 'akuda restore shop --latest'];
    const TOLD = ['<b>A client writes to the database.</b> 9,699 rows are confirmed before the server dies.',
      '<b>Every change is copied to your bucket,</b> encrypted, normally within about 10 seconds.',
      '<b>Google Cloud deletes the server and its disk.</b> What is left is the bucket and the recovery kit.',
      '<b>One command builds it again</b> on another server, from the bucket.',
      '<b>9,325 of 9,699 rows are back.</b> The last 374, or 2.79 seconds, are lost. There are no holes before them.'];
    const arc = i => (i < 50 ? -1 : 1) * (26 + noise(i) * 34);
    const at = (i, left) => [left + (i % COLS) * 23.4 + 9, 74 + Math.floor(i / COLS) * 23.4];
    const L = 23, R = 308;
    let stage = 3, shown = -1;
    const draw = (s, dt) => {
      s.t += dt;
      if (s.t >= LEN[stage]) { s.t = 0; stage = (stage + 1) % 4; }
      const t = s.t, k = cv.width / 560;
      const part4 = stage === 3 && t > 3700, view = stage + part4;
      if (shown !== view) {
        shown = view; $('told').innerHTML = TOLD[view];
        buttons.forEach((b, i) => { b.setAttribute('aria-pressed', i === stage); b.lastChild.style.setProperty('--k', 0); });
      }
      const typed = CMD[stage].slice(0, Math.ceil(t / 34));
      if ($('cmd').textContent !== typed) $('cmd').textContent = typed;
      buttons[stage].lastChild.style.setProperty('--k', t / LEN[stage]);
      g.setTransform(k, 0, 0, k, 0, 0); g.clearRect(0, 0, 560, 372);
      const px = Math.max(14, 13 / (cv.clientWidth / 560));
      g.font = `500 ${px}px Inter, sans-serif`; g.textBaseline = 'middle';
      const text = (x, a, b, alpha = 1) => { g.fillStyle = color.ink; g.textAlign = 'left'; g.fillText(a, x, 38); g.globalAlpha = alpha; g.fillStyle = color.soft; g.textAlign = 'right'; g.fillText(b, x + 229, 38); g.globalAlpha = 1; };
      text(L, ['Server', 'Server', 'Deleted', 'New server'][stage], ['writing', '9,699 rows', 'disk too', part4 ? '9,325 rows' : 'restoring'][stage]);
      text(R, 'Your bucket', stage ? 'encrypted' : 'empty');
      for (let i = 0; i < N; i++) { // the empty places
        const [x, y] = at(i, L), [u, v] = at(i, R);
        block(g, x, y, 18, color.cell, stage === 2 ? 1 - .5 * out3(t / 900) : 1); block(g, u, v, 18, color.cell);
      }
      for (let i = 0; i < N; i++) {
        const [x, y] = at(i, L), [u, v] = at(i, R), n = i / N, lost = i >= whole, part = i === whole ? KEPT - whole : 0;
        if (stage === 0) block(g, x, y, 18 * out3((t - 500 - n * 2900) / 380), color.row);
        if (stage === 1) {
          block(g, x, y, 18, color.row);
          const p = clamp((t - 450 - n * 2300) / 720);
          if (!lost && p > 0) {
            const q = io(p);
            if (p < 1) block(g, x + (u - x) * q, y + (v - y) * q - Math.sin(q * Math.PI) * arc(i), 18 - 5 * Math.sin(q * Math.PI), color.safe, 1, (1 - q) * 1.2);
            else block(g, u, v, 18, color.safe);
          }
        }
        if (stage === 2) {
          const p = clamp((t - 700 - noise(i) * 700) / 1500);
          block(g, x + (noise(i + 300) - .5) * 60 * p, y - 24 * p + 330 * p * p, 18 * (1 - .4 * p), p > .02 ? color.lost : color.row, 1 - p * p, p * (noise(i + 90) - .5) * 7);
          if (!lost) block(g, u, v, 18 + 2.4 * Math.max(0, Math.sin((t - 1900) / 260 - n * 7)) * (t > 1900), color.safe);
        }
        if (stage === 3) {
          if (!lost) block(g, u, v, 18, color.safe);
          const p = clamp((t - 900 - n * 2000) / 760), q = io(p);
          if (!lost && p > 0) {
            if (p < 1) block(g, u + (x - u) * q, v + (y - v) * q - Math.sin(q * Math.PI) * arc(i), 18 - 5 * Math.sin(q * Math.PI), color.safe, 1, (q - 1) * 1.2);
            else block(g, x, y, 18, color.row);
          }
          if (lost) block(g, x, y, 18 * out3((t - 3700 - (i - whole) * 90) / 420), color.lost);
          if (part && t > 3700) { g.fillStyle = color.row; g.globalAlpha = out3((t - 3700) / 420); g.beginPath(); g.roundRect(x - 9, y - 9, 18 * part, 18, 2.9); g.fill(); g.globalAlpha = 1; }
        }
      }
    };
    const s = scene(cv, draw);
    s.t = LEN[3] - 1; // as it ends, for those who want no motion
    const from = i => { stage = i; s.t = calm.matches || paused ? LEN[i] - 1 : 0; shown = -1; draw(s, 0); };
    buttons.forEach((b, i) => { b.onclick = () => from(i); });
    if (!calm.matches) from(0); else draw(s, 0);
    document.fonts?.ready.then(() => draw(s, 0));
    $('pause').onclick = () => {
      paused = !paused; root.classList.toggle('still', paused);
      $('pause').setAttribute('aria-pressed', paused); $('pause').setAttribute('aria-label', paused ? 'Play the animations' : 'Pause the animations');
      $('pause').querySelector('path').setAttribute('d', paused ? 'M6 4l8 5-8 5z' : 'M6 4v10M12 4v10');
      wake();
    };
  }

  const TESTS = [
    ['F1', 'Kill the uploader half way', 'The files are sent again. 784 of 784 rows restored.', 'f1.txt'],
    ['F2', 'Fork a database under load', 'The fork is refused with 403. The original restores with 0 rows lost.', 'f2.txt'],
    ['F3', 'The same, without the guest service', 'The original is just as safe, but one of its writes waited 28.6 s.', 'f3.txt'],
    ['F4', 'Delete a file from the backups', 'The restore stops and names it. Times before the gap still work.', 'f4.txt'],
    ['F5', 'Corrupt a file in the backups', 'The restore fails, and nobody can connect to the result.', 'f5.txt'],
    ['F6', 'Cut the way to the bucket for 5 minutes', 'The database keeps working. 15,979 of 15,979 rows restored.', 'f6.txt'],
    ['F7', 'Stop the gateway during a restore', 'The restore waits, goes on after 31 s, and loses 0 rows.', 'f7.txt'],
    ['F8', 'Delete the server and its disk', 'Back on a new server, with 2.79 s of writes lost and no holes.', 'f8-part-2.txt'],
    ['F9', 'Ask for a time that is not covered', 'Refused, with the times that are. Nothing is made.', 'f9.txt'],
    ['F10', 'Cut the power, then bring the old server back', 'It can write only to its old archive, never to the new one.', 'f10.txt'],
  ];
  if ($('list')) {
    $('list').innerHTML = TESTS.map(([id, what, got, file]) => `<li><a href="${repo + file}"><i>${id}</i><b>${what}</b><svg aria-hidden="true"><use href="#go"/></svg><span>${got}</span></a></li>`).join('');
    $('belt').innerHTML = [...TESTS, ...TESTS].map(t => `<span>${ok}${t[1]}</span>`).join('');
  }

  // Lines appear one after the other.
  const lines = (el, text, wait = 0) => { el.style.setProperty('--d', wait + 'ms'); el.innerHTML = text.split('\n').map((l, i) => `<div class="ln" style="--n:${i}">${l || '&nbsp;'}</div>`).join(''); };
  const ticks = (el, all, wait) => { el.style.setProperty('--d', wait + 'ms'); el.innerHTML = all.map((l, i) => `<li class="ln" style="--n:${i * 3}">${ok}<span>${l}</span></li>`).join(''); };
  const arrows = (tabs, pick) => tabs.forEach((t, i) => {
    t.onclick = () => pick(i, true);
    t.onkeydown = e => { const d = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[e.key]; if (d) { e.preventDefault(); const n = (i + d + tabs.length) % tabs.length; pick(n, true); tabs[n].focus(); } };
  });
  const select = (tabs, i, panel) => { tabs.forEach((t, j) => { t.setAttribute('aria-selected', i === j); t.tabIndex = i === j ? 0 : -1; }); panel.setAttribute('aria-labelledby', tabs[i].id); };

  if ($('steps')) {
    const STEPS = [
      ['Create', 'Postgres starts in a virtax machine of its own, with no internet access.', 'Your server', 'f8-part-1.txt#L29', `<b>$ akuda create shop --disk 5G --from $IP/32</b>
The recovery kit is in shop.recovery.json.
It holds the only key to the backups.
Type "shop" once you have saved it: <b>shop</b>
machine mch_1762af… will own lin_01MAY1F6…
Postgres runs, taking the first base backup
<em>created shop in 15 s</em> on machine mch_1762af…
first base backup:  done, so it can be restored
callers:            10.132.0.10/32`, ['A Postgres 17 database', 'A recovery kit with its only key', 'A first backup in your bucket']],
      ['Watch', 'Status says whether it is protected, and how many seconds a crash would cost now.', 'Your server', 'f8-part-1.txt#L48', `<b>$ akuda status shop</b>
<em>shop: PROTECTED</em>
  at risk   0 s, every commit is in the bucket
  window    the end of its backup, 10:00:07Z
  backups   1, the last finished at 10:00:06Z
  machine   mch_1762af…, running
  disk      4.8 of 4.9 GiB free
  port      open to 10.132.0.10/32`, ['One word that tells you if you are safe', 'The seconds at risk', 'The times you can go back to']],
      ['Rehearse', 'A drill restores the real backups on a spare machine and checks every table.', 'Your server', 'f8-part-1.txt#L63', `<b>$ akuda drill shop --kit shop.recovery.json</b>
shop can be restored to 10:00:07Z to 10:00:16Z
machine mch_ce8aef… will own nothing
recovery has ended after 16 s, verifying
verified, removing the machine
<em>the drill of shop passed</em>: it can be restored
recovery 16.4 s, verification 0.7 s, total 17.6 s
Its machine is removed.`, ['Proof that the backups work', 'Proof that your kit is the right one', 'Nothing left behind']],
      ['Restore', 'On another server, with the kit. Nobody can connect before the data is checked.', 'Another server', 'f8-part-2.txt#L328', `<b>$ akuda restore shop --latest --from $IP/32 --kit …</b>
machine mch_681063… will own lin_01MAY1TC…
recovery has ended after 27 s, verifying
verified, taking the first base backup
<em>restored shop</em> on machine mch_681063…
recovery 26.9 s, verification 0.5 s, total 31.2 s

<b>$ writer verify --log rows.log</b>
rows lost     <s>374</s>
seconds lost  <s>2.79</s>
holes         <em>0</em>`, ['The database, on a new machine', 'The same passwords as before', 'A new first backup, so it is protected again']],
    ];
    $('steps').innerHTML = STEPS.map((s, i) => `<button type="button" role="tab" id="s${i}" aria-controls="win"><b>${s[0]}</b><span><q>${s[1]}</q></span><i></i></button>`).join('');
    const tabs = $$('#steps button'), TURN = 8000;
    let now = 0, mine = false; // mine: the visitor chose a step, so it stays
    const pick = (i, by) => {
      now = i; mine ||= !!by; auto.t = 0; select(tabs, i, $('win'));
      tabs.forEach((t, j) => t.lastChild.style.setProperty('--k', mine && i === j ? 1 : 0));
      const [, , where, file, text, have] = STEPS[i];
      $('where').textContent = where; $('full').href = repo + file; lines($('out'), text); ticks($('have'), have, 420);
    };
    const auto = scene($('win'), (s, dt) => {
      if (mine || !dt || $('win').matches(':hover, :focus-within')) return;
      s.t += dt; tabs[now].lastChild.style.setProperty('--k', clamp(s.t / TURN));
      if (s.t > TURN) pick((now + 1) % STEPS.length);
    });
    arrows(tabs, pick); pick(0);
  }

  if ($('tabs')) {
    const MORE = [
      ['Undo a mistake', `<b>$ akuda restore shop --at "2026-12-28T10:01:14Z" \\
    --from $IP/32 --replace --kit shop.recovery.json</b>
stopping the original, machine mch_681063…
recovery has ended after 21 s, verifying
<em>restored shop</em> on machine mch_fe5f27…
last commit: 2026-12-28T10:01:13.993171Z
original:    stopped, and its disks are kept`, ['0 of 4,848 rows lost up to the chosen time', 'Nothing from after it', 'The old machine is stopped and kept, not deleted']],
      ['Look first', `<b>$ akuda restore shop --latest --dry-run \\
    --kit shop.recovery.json</b>
lin_01MAXZEK… can be restored to
  2026-12-28T09:24:55Z to 2026-12-28T09:25:01Z
backup base_…04, WAL up to …06`, ['Shows the times you can restore to', 'Makes nothing and changes nothing', 'Works while the database runs']],
      ['Test on real data', `<b>$ akuda fork shop --name shop-test --from $IP/32</b>
machine mch_513498… is a copy of mch_1762af…
<em>forked shop as shop-test in 11.5 s</em>
It owns no lineage: nothing it writes is
backed up, and it cannot touch the backups of shop.
archiving:  off`, ['A running copy with a password of its own', 'Break it freely: the original is not touched', 'It is not backed up, so keep nothing in it']],
      ['Use it in a script', `<b>$ akuda status shop --json | jq -r .state</b>
<em>PROTECTED</em>

<b>$ akuda status shop --json | jq .seconds_at_risk</b>
0`, ['Every command has --json', 'Exit codes say what went wrong', 'The guide has a script that warns you']],
    ];
    $('tabs').innerHTML = MORE.map((m, i) => `<button type="button" role="tab" id="m${i}" aria-controls="sheet">${m[0]}</button>`).join('') + '<i></i>';
    const tabs = $$('#tabs button'), bar = $('tabs').lastChild;
    let now = 0;
    const slide = () => { bar.style.transform = `translateX(${tabs[now].offsetLeft}px) scaleX(${tabs[now].offsetWidth})`; };
    const pick = i => { now = i; select(tabs, i, $('sheet')); slide(); lines($('mout'), MORE[i][1]); ticks($('mhave'), MORE[i][2], 260); };
    arrows(tabs, pick); pick(0);
    const fit = new ResizeObserver(slide); fit.observe($('tabs')); document.fonts?.ready.then(slide);
  }

  // The last picture: a database of blocks is lost and built again.
  if ($('wave')) {
    const MAP = ['...............', '....#######....', '...#########...', '...#########...', '...o#######o...', '...#ooooooo#...', '...#########...', '...#########...', '...o#######o...', '...#ooooooo#...', '...#########...', '...#########...', '....#######....', '...............', '...............'];
    const S = MAP.length, cv = $('wave'), g = cv.getContext('2d'), CYCLE = 9000, mouse = { x: -9, y: -9 };
    cv.onpointermove = e => { const r = cv.getBoundingClientRect(); mouse.x = (e.clientX - r.left) / r.width * S - .5; mouse.y = (e.clientY - r.top) / r.height * S - .5; };
    cv.onpointerleave = () => { mouse.x = mouse.y = -9; };
    const s = scene(cv, (s, dt) => {
      s.t = (s.t + dt) % CYCLE;
      const u = cv.width / S, t = s.t;
      g.clearRect(0, 0, cv.width, cv.height);
      for (let y = 0; y < S; y++) for (let x = 0; x < S; x++) {
        const i = y * S + x, c = MAP[y][x], cx = (x + .5) * u, cy = (y + .5) * u, w = u * .84;
        const near = Math.max(0, 1 - Math.hypot(x - mouse.x, y - mouse.y) / 2.6);
        block(g, cx, cy, w * (1 - .16 * near), color.cell);
        // It falls apart from the right, and is built again behind a blue front.
        const gone = clamp((t - 4600 - (S - x) * 70 - noise(i) * 380) / 900), front = (t - 300) / 2400 * (S + 9) - (x + (S - y) * .5), built = clamp(front / 2);
        if (front > 0 && front < 2.4 && t < 4000) block(g, cx, cy, w, color.safe, .55 * (1 - front / 2.4));
        if (c === '.') continue;
        const fill = c === 'o' ? color.safe : color.row;
        if (t < 4600) block(g, cx, cy, w * out3(built) * (1 - .1 * near), front < 3.4 ? color.safe : fill);
        else block(g, cx + gone * (noise(i + 7) + .2) * u * 2.6, cy - gone * (noise(i + 40) - .35) * u * 2.4, w * (1 - gone), gone > .03 ? color.lost : fill, 1 - gone, gone * 1.6);
      }
    });
    s.t = 4500; if (!calm.matches) { const o = new IntersectionObserver(([e]) => { if (e.isIntersecting) { s.t = 0; o.disconnect(); } }, { threshold: .3 }); o.observe(cv); }
  }

  // The guide: the list beside the text follows it, and the search shortens the list of problems.
  if ($('toc')) {
    const links = $$('#toc a'), bar = $('toc').querySelector('i'), parts = links.map(a => $(a.hash.slice(1)));
    const follow = () => {
      let i = parts.findLastIndex(p => p.getBoundingClientRect().top < 170);
      if (innerHeight + scrollY > root.scrollHeight - 40) i = parts.length - 1;
      i = Math.max(0, i);
      links.forEach((a, j) => { a.classList.toggle('on', i === j); i === j ? a.setAttribute('aria-current', 'true') : a.removeAttribute('aria-current'); });
      bar.style.transform = `translateY(${links[i].offsetTop}px)`; bar.style.height = links[i].offsetHeight + 'px';
    };
    addEventListener('scroll', follow, { passive: true }); addEventListener('resize', follow); follow(); document.fonts?.ready.then(follow);
    const all = $$('#problems details'), groups = $$('#problems h3'), text = new Map();
    for (const h of groups) for (let e = h.nextElementSibling; e?.tagName === 'DETAILS'; e = e.nextElementSibling) text.set(e, (h.textContent + ' ' + e.textContent).toLowerCase());
    $('find').oninput = () => {
      const words = $('find').value.toLowerCase().split(/\s+/).filter(Boolean);
      let n = 0;
      for (const d of all) { d.hidden = !words.every(w => text.get(d).includes(w)); n += !d.hidden; }
      for (const h of groups) { let e = h.nextElementSibling, some = false; while (e?.tagName === 'DETAILS') { some ||= !e.hidden; e = e.nextElementSibling; } h.hidden = !some; }
      $('none').hidden = n > 0; $('count').textContent = words.length ? `${n} ${n === 1 ? 'problem matches' : 'problems match'}` : '';
    };
    const open = () => { const d = location.hash && $(location.hash.slice(1)); if (d?.tagName === 'DETAILS') { d.open = true; d.scrollIntoView(); } };
    addEventListener('hashchange', open); open();
    $$('.tocm a').forEach(a => a.addEventListener('click', () => { a.closest('details').open = false; }));
  }
}
