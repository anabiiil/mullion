/*
 * share.js — sharing a site through a temporary public link (share.go,
 * app/share.go). It draws:
 *   - the Share dialog, opened by the project page's Share button;
 *   - the live card in the project page's header (link, password behind
 *     a reveal, QR code, countdown, Copy, Extend, Stop), and the
 *     starting, ended and failed states in the same place;
 *   - a badge for site cards and project tabs (MullionShare.badge), and
 *     a line per active share on the Overview page (#share-overview).
 *
 * project.js calls MullionShare.mountHero(heroEl, site) after drawing
 * its header; index.html calls MullionShare.badge(name). Every value put
 * in HTML goes through esc(); the QR code is SVG drawn by the server
 * from the link alone.
 */
(function () {
  'use strict';
  if (window.MullionShare) return;

  if (!document.querySelector('link[href="/share.css"]')) {
    const l = document.createElement('link');
    l.rel = 'stylesheet';
    l.href = '/share.css';
    document.head.appendChild(l);
  }

  /* ── panel plumbing (globals from index.html, with fallbacks) ───── */
  const G = name => (typeof window[name] === 'function' ? window[name] : null);
  const TOKEN = new URLSearchParams(location.search).get('t') || '';
  async function call(path, body) {
    if (G('api')) return G('api')(path, body === undefined ? {} : body);
    const res = await fetch(path, {
      method: 'POST',
      headers: { 'X-Mullion-Token': TOKEN, 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
    });
    const out = await res.json();
    if (!out.ok) throw new Error(out.error || 'request failed');
    return out.data;
  }
  const say = msg => (G('toast') ? G('toast')(msg) : console.log(msg));
  const confirmBox = opts => (G('confirmModal') ? G('confirmModal')(opts) : Promise.resolve(window.confirm(opts.title)));
  const esc = s => String(s == null ? '' : s).replace(/[&<>"']/g, c =>
    ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  async function copyText(text) {
    try { await navigator.clipboard.writeText(text); return true; } catch {}
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.cssText = 'position:fixed;opacity:0;top:0;left:0';
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand('copy'); } catch {}
    ta.remove();
    return ok;
  }

  const I = d => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`;
  const ICON = {
    share: I('<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><path d="M8.6 13.5l6.8 4M15.4 6.5l-6.8 4"/>'),
    copy: I('<rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>'),
    open: I('<path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/><path d="M15 3h6v6"/><path d="M10 14L21 3"/>'),
    eye: I('<path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"/><circle cx="12" cy="12" r="3"/>'),
    eyeOff: I('<path d="M17.9 17.9A10.4 10.4 0 0 1 12 20C5 20 1 12 1 12a18.5 18.5 0 0 1 5.1-5.9M9.9 4.2A9.6 9.6 0 0 1 12 4c7 0 11 8 11 8a18.6 18.6 0 0 1-2.2 3.2"/><path d="M14.1 14.1a3 3 0 1 1-4.2-4.2"/><path d="M1 1l22 22"/>'),
    globe: I('<circle cx="12" cy="12" r="10"/><path d="M2 12h20"/><path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/>'),
    warn: I('<path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/><path d="M12 9v4"/><path d="M12 17h.01"/>'),
    refresh: I('<path d="M23 4v6h-6"/><path d="M20.5 15a9 9 0 1 1-2.1-9.4L23 10"/>'),
  };

  const DURATIONS = [[30, '30 min'], [60, '1 hour'], [240, '4 hours'], [480, '8 hours']];
  const EXTENDS = [[30, '+30 min'], [60, '+1 hour'], [240, '+4 hours']];
  const ALPHABET = 'abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789';
  const MIN_PASSWORD = 8;

  // A fresh 16-character password like the server's (crypto random,
  // unbiased), for the dialog's "New" button.
  function newPassword() {
    const out = [];
    const buf = new Uint8Array(1);
    const limit = 256 - (256 % ALPHABET.length);
    while (out.length < 16) {
      crypto.getRandomValues(buf);
      if (buf[0] < limit) out.push(ALPHABET[buf[0] % ALPHABET.length]);
    }
    return out.join('').replace(/(.{4})(?=.)/g, '$1-');
  }

  const fmtClock = iso => new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  function fmtLeft(iso) {
    const s = Math.max(0, Math.floor((Date.parse(iso) - Date.now()) / 1000));
    if (s <= 0) return 'ending…';
    const h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60), sec = s % 60;
    if (h) return `${h}h ${String(m).padStart(2, '0')}m left`;
    if (m >= 10) return `${m}m left`;
    if (!m) return `${sec}s left`;
    return `${m}m ${String(sec).padStart(2, '0')}s left`;
  }

  /* ── state ─────────────────────────────────────────────────────── */
  let list = [];            // /api/share/list: every share, no passwords
  let listSig = '';
  const ended = {};         // site -> {url, expires}: was live, now gone
  const failed = {};        // site -> message of a failed start
  const starting = {};      // site -> {job, status}
  const infos = {};         // site -> /api/share/info answer (password, QR)
  const heroes = new Map(); // site -> the project header it is drawn in
  const revealed = {};      // site -> password shown
  const slotSigs = new WeakMap(); // slot element -> the markup last drawn in it

  const shareOf = site => list.find(v => v.site === site) || null;
  const live = v => v && v.status === 'ready';

  async function poll() {
    let next;
    try { next = await call('/api/share/list', {}); } catch { return; }
    if (!Array.isArray(next)) next = [];
    const sig = JSON.stringify(next.map(v => [v.site, v.status, v.url, v.expires, v.error]));
    if (sig === listSig) return;
    const before = list;
    list = next;
    listSig = sig;
    for (const v of before) {
      const now = shareOf(v.site);
      if (live(v) && !now && !starting[v.site]) ended[v.site] = { url: v.url, expires: v.expires };
    }
    for (const v of next) {
      delete ended[v.site];
      // Listed once as the agent or a sweep removes it: keep the reason
      // on the page until dismissed.
      if (v.status === 'failed') failed[v.site] = 'The share stopped: ' + (v.error || 'no reason given');
    }
    changed();
  }

  // changed repaints everything that shows shares.
  function changed() {
    window.dispatchEvent(new CustomEvent('mullion:shares', { detail: { list: list.slice() } }));
    for (const site of heroes.keys()) paintHero(site);
    paintOverview();
    try { if (G('renderSites')) G('renderSites')(true); } catch {}
    try { if (G('renderTabStrip')) G('renderTabStrip')(); } catch {}
  }

  setInterval(() => { if (document.visibilityState === 'visible') poll(); }, 5000);
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') poll(); });
  setTimeout(poll, 300);

  // Countdowns tick every second; a share that just ran out is read again.
  setInterval(() => {
    document.querySelectorAll('[data-share-left]').forEach(el => { el.textContent = fmtLeft(el.dataset.shareLeft); });
    if (list.some(v => live(v) && Date.parse(v.expires) < Date.now() - 1500)) poll();
  }, 1000);

  /* ── badge (site cards, tabs) and the Overview line ─────────────── */
  function badge(site, small) {
    const v = shareOf(site);
    if (!v && !starting[site]) return '';
    if (v && v.status === 'failed') return '';
    if (!live(v)) {
      return small ? '<span class="sh-dot starting" title="Sharing is starting…"></span>'
        : '<span class="badge sh-badge starting" title="Sharing is starting…">Sharing…</span>';
    }
    const title = `Shared publicly until ${fmtClock(v.expires)}: ${v.url}`;
    return small ? `<span class="sh-dot" title="${esc(title)}" aria-label="shared publicly"></span>`
      : `<span class="badge sh-badge" title="${esc(title)}">${ICON.globe}Shared</span>`;
  }

  function paintOverview() {
    const el = document.getElementById('share-overview');
    if (!el) return;
    const rows = list.filter(v => v.status !== 'failed');
    el.hidden = !rows.length;
    if (!rows.length) { el.innerHTML = ''; return; }
    el.innerHTML = rows.map(v => `<div class="sh-ov-row" data-site="${esc(v.site)}">
        <span class="sh-ov-ic">${ICON.globe}</span>
        <span class="sh-ov-txt"><b>${esc(v.site)}</b> is shared publicly
          ${live(v) ? `at <a href="${esc(v.url)}" target="_blank" rel="noopener" class="mono">${esc(v.url.replace(/^https:\/\//, ''))}</a>
          · <span data-share-left="${esc(v.expires)}">${esc(fmtLeft(v.expires))}</span>` : '<span class="muted">— starting…</span>'}</span>
        <span class="sh-ov-act"><button class="sm" data-ov="manage">Manage</button>${live(v) ? '<button class="sm danger" data-ov="stop">Stop</button>' : ''}</span>
      </div>`).join('');
    el.querySelectorAll('[data-ov]').forEach(b => {
      const site = b.closest('[data-site]').dataset.site;
      b.onclick = () => (b.dataset.ov === 'stop' ? stopShare(site) : (location.hash = '#project/' + encodeURIComponent(site)));
    });
  }

  /* ── the project page's header ─────────────────────────────────── */
  async function mountHero(heroEl, site) {
    if (!heroEl) return;
    heroes.set(site, heroEl);
    const btn = heroEl.querySelector('[data-hero="share"]');
    if (btn) btn.onclick = () => (live(shareOf(site)) ? focusCard(site) : openDialog(site));
    paintHero(site);
    if (!infos[site]) {
      await loadInfo(site);
      const job = infos[site] && infos[site].job;
      if (job && !starting[site]) { starting[site] = { job, status: 'Starting…' }; follow(site, job); }
      paintHero(site);
    }
  }

  async function loadInfo(site) {
    try { infos[site] = await call('/api/share/info', { site }); } catch (e) { infos[site] = null; }
    return infos[site];
  }

  function focusCard(site) {
    const el = heroes.get(site);
    const card = el && el.querySelector('.sh-card');
    if (!card) return;
    card.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    const b = card.querySelector('[data-sh="copy"]');
    if (b) b.focus();
  }

  function paintHero(site) {
    const el = heroes.get(site);
    if (!el || !el.isConnected) { heroes.delete(site); return; }
    const slot = el.querySelector('[data-share-slot]');
    const btn = el.querySelector('[data-hero="share"]');
    if (!slot) return;
    const v = shareOf(site);
    let html = '';
    if (starting[site]) html = startingCard(site, starting[site].status);
    else if (live(v)) {
      const info = infos[site];
      if (!info || !info.share || info.share.url !== v.url) {
        loadInfo(site).then(() => paintHero(site));
        html = '<div class="sh-card sh-slim"><div class="spin"></div><span>Reading the share…</span></div>';
      } else html = liveCard(site, v, info);
    } else if (v && v.status === 'starting') html = startingCard(site, 'Starting (from another window or the terminal)…', true);
    else if (v && v.status === 'failed') html = failedCard(site, 'The share stopped: ' + (v.error || 'no reason given'));
    else if (failed[site]) html = failedCard(site, failed[site]);
    else if (ended[site]) html = endedCard(site, ended[site]);
    // The last drawn markup is kept here, not in the page: it holds the
    // password.
    if (slotSigs.get(slot) !== html) { slot.innerHTML = html; slotSigs.set(slot, html); wire(site, slot); }
    if (btn) {
      btn.classList.toggle('sh-on', live(v));
      btn.disabled = !!starting[site] || (v && v.status === 'starting');
      btn.innerHTML = ICON.share + (live(v) ? 'Shared' : starting[site] ? 'Sharing…' : 'Share');
      btn.title = live(v) ? 'Shared publicly — see the card below' : 'Share this site through a temporary, password-protected public link';
    }
  }

  function startingCard(site, status, foreign) {
    return `<div class="sh-card sh-slim" role="status"><div class="spin"></div>
      <span class="sh-status" data-sh="status">${esc(status)}</span><span class="spacer"></span>
      ${foreign ? '' : '<button class="sm" data-sh="cancel">Cancel</button>'}</div>`;
  }

  function failedCard(site, msg) {
    msg = String(msg || 'Sharing failed');
    msg = msg.charAt(0).toUpperCase() + msg.slice(1);
    return `<div class="sh-card sh-slim sh-bad" role="alert">${ICON.warn}<span class="sh-msg">${esc(msg)}</span><span class="spacer"></span>
      <button class="sm" data-sh="again">Try again</button><button class="sm" data-sh="dismiss">Dismiss</button></div>`;
  }

  function endedCard(site, e) {
    return `<div class="sh-card sh-slim sh-ended">${ICON.globe}<span class="sh-msg">The share ended${e.expires && Date.parse(e.expires) <= Date.now() + 2000 ? ' at ' + esc(fmtClock(e.expires)) : ''}; the link no longer works.</span>
      <span class="spacer"></span><button class="sm" data-sh="again">Share again</button><button class="sm" data-sh="dismiss">Dismiss</button></div>`;
  }

  function liveCard(site, v, info) {
    const s = info.share;
    const pw = s.password || '';
    const shown = !!revealed[site];
    const maxEnd = Date.now() + (info.maxMinutes || 1440) * 60000;
    const ext = EXTENDS.map(([m, label]) =>
      `<button class="sm" data-sh="extend" data-min="${m}" ${Date.parse(v.expires) + m * 60000 > maxEnd ? 'disabled title="A share can run for at most 24 hours from now"' : ''}>${label}</button>`).join('');
    const open = (s.open || []).length
      ? `<div class="sh-open"><span class="label">Open without the password</span>${s.open.map(p => `<code>${esc(p)}</code>`).join('')}</div>` : '';
    return `<section class="sh-card sh-live" aria-label="Public link of ${esc(site)}">
      ${info.qr ? `<div class="sh-qr" title="Scan for the link (the password isn't in the code)">${info.qr}<span>Link only — not the password</span></div>` : ''}
      <div class="sh-main">
        <div class="sh-head"><span class="sh-live-dot" aria-hidden="true"></span><b>Shared publicly</b>
          <span class="muted">until ${esc(fmtClock(v.expires))} ·</span> <span class="sh-left" data-share-left="${esc(v.expires)}">${esc(fmtLeft(v.expires))}</span></div>
        <div class="sh-field"><span class="label">Link</span>
          <input type="text" class="mono" readonly value="${esc(v.url)}" aria-label="Public link" data-sh="url">
          <button class="sm" data-sh="copy">${ICON.copy}Copy</button>
          <button class="sm" data-sh="open" title="Open the public link">${ICON.open}Open</button></div>
        <div class="sh-field"><span class="label">Password</span>
          <input class="mono${shown ? '' : ' sh-masked'}" readonly type="${shown ? 'text' : 'password'}" value="${esc(pw)}" aria-label="Password" data-sh="pw">
          <button class="sm" data-sh="reveal" aria-pressed="${shown}">${shown ? ICON.eyeOff + 'Hide' : ICON.eye + 'Reveal'}</button>
          <button class="sm" data-sh="copypw">${ICON.copy}Copy</button></div>
        ${open}
        ${s.note ? `<div class="sh-note">${esc(s.note)}</div>` : ''}
        <div class="sh-actions"><span class="label">Extend</span>${ext}<span class="spacer"></span>
          <button class="sm danger" data-sh="stop">Stop sharing</button></div>
      </div>
    </section>`;
  }

  function wire(site, slot) {
    const q = k => slot.querySelector(`[data-sh="${k}"]`);
    const v = shareOf(site);
    if (q('copy')) q('copy').onclick = async () => say(await copyText(v.url) ? 'Link copied' : 'Could not copy — ' + v.url);
    if (q('open')) q('open').onclick = () => window.open(v.url, '_blank', 'noopener');
    if (q('reveal')) q('reveal').onclick = () => { revealed[site] = !revealed[site]; paintHero(site); };
    if (q('copypw')) q('copypw').onclick = async () => {
      const pw = infos[site] && infos[site].share ? infos[site].share.password : '';
      say(await copyText(pw) ? 'Password copied' : 'Could not copy the password');
    };
    slot.querySelectorAll('[data-sh="extend"]').forEach(b => { b.onclick = () => extend(site, +b.dataset.min); });
    if (q('stop')) q('stop').onclick = () => stopShare(site);
    if (q('cancel')) q('cancel').onclick = () => cancelStart(site);
    if (q('again')) q('again').onclick = () => { delete failed[site]; delete ended[site]; paintHero(site); openDialog(site); };
    if (q('dismiss')) q('dismiss').onclick = () => {
      const v = shareOf(site);
      delete failed[site]; delete ended[site];
      // A kept failure goes from the list too.
      if (v && v.status === 'failed') { call('/api/share/stop', { site }).catch(() => {}).then(() => { listSig = ''; poll(); }); }
      paintHero(site);
    };
  }

  async function extend(site, minutes) {
    try {
      const v = await call('/api/share/extend', { site, minutes });
      say('The link now works until ' + fmtClock(v.expires));
    } catch (e) { say('Error: ' + e.message); }
    await poll();
  }

  async function stopShare(site) {
    const ok = await confirmBox({ title: 'Stop sharing ' + esc(site) + '?', message: 'The public link stops working at once, for everyone who has it.', confirmText: 'Stop sharing', danger: true });
    if (!ok) return;
    try { await call('/api/share/stop', { site }); } catch (e) { return say('Error: ' + e.message); }
    const v = shareOf(site);
    list = list.filter(x => x.site !== site);
    listSig = '';
    delete infos[site];
    delete ended[site];
    say(v ? 'Stopped sharing ' + site : 'Not shared any more');
    changed();
    poll();
  }

  async function cancelStart(site) {
    const st = starting[site];
    if (!st || !st.job) return;
    try { await call('/api/project/cancel', { id: st.job }); } catch (e) { say('Error: ' + e.message); }
  }

  /* ── starting a share (a job: the first share downloads cloudflared) ── */
  async function start(site, body) {
    delete failed[site];
    delete ended[site];
    starting[site] = { job: null, status: 'Starting…' };
    changed();
    let id;
    try { ({ job: id } = await call('/api/share/start', body)); } catch (e) {
      delete starting[site];
      failed[site] = e.message;
      changed();
      return;
    }
    starting[site].job = id;
    follow(site, id);
  }

  async function follow(site, id) {
    for (;;) {
      await sleep(700);
      let st;
      try { st = await call('/api/job', { id }); } catch (e) { st = { done: true, error: e.message }; }
      const cur = starting[site];
      if (!cur) return;
      if (st.status && st.status !== cur.status) {
        cur.status = st.status;
        const el = heroes.get(site);
        const label = el && el.querySelector('[data-sh="status"]');
        if (label) label.textContent = st.status;
      }
      if (!st.done) continue;
      delete starting[site];
      delete infos[site];
      if (st.error && st.error !== 'stopped') failed[site] = st.error;
      else if (!st.error) say(site + ' is shared — copy the link and the password from the card');
      listSig = '';
      await poll();
      changed();
      if (!st.error) setTimeout(() => focusCard(site), 400);
      return;
    }
  }

  /* ── the Share dialog ──────────────────────────────────────────── */
  async function openDialog(site) {
    const info = await loadInfo(site);
    if (!info) return say('Error: could not read ' + site);
    if (info.share && live(shareOf(site))) return focusCard(site);
    const backdrop = document.createElement('div');
    backdrop.className = 'modal-backdrop';
    const card = document.createElement('form');
    card.className = 'modal-card sh-dialog';
    card.setAttribute('role', 'dialog');
    card.setAttribute('aria-modal', 'true');
    card.setAttribute('aria-labelledby', 'sh-dlg-title');
    card.noValidate = true;
    if (info.refused) {
      card.innerHTML = `<div class="modal-icon danger">${ICON.warn}</div>
        <h3 class="modal-title" id="sh-dlg-title">${esc(info.host)} can't be shared</h3>
        <p class="modal-message">${esc(info.refused)}</p>
        <div class="modal-actions"><button type="submit" class="primary">Close</button></div>`;
    } else {
      const warn = (info.warnings || []).map(w => `<div class="sh-warn">${ICON.warn}<span>${esc(w)}</span></div>`).join('');
      const exposed = (info.exposed || []).length ? `<div class="sh-warn sh-exposed">${ICON.warn}<span>Everything in the site's web root is reachable through the link, including
          ${info.exposed.map(f => `<code>${esc(f)}</code>`).join(' ')}. Names starting with a dot are refused by the share itself; move the others out of the web root.</span></div>
        <label class="modal-check"><input type="checkbox" id="sh-expok"><span><span class="ct">Share these files too</span></span></label>` : '';
      card.innerHTML = `<h3 class="modal-title" id="sh-dlg-title">${ICON.share}Share ${esc(info.host)}</h3>
        <p class="modal-message">Anyone with the link <b>and</b> the password can open this site from the internet, through Cloudflare, until the time runs out.</p>
        ${warn}${exposed}
        <fieldset class="sh-group"><legend>The link works for</legend>
          <div class="sh-seg" role="radiogroup">${DURATIONS.map(([m, label]) =>
            `<label><input type="radio" name="sh-dur" value="${m}" ${m === 60 ? 'checked' : ''}><span>${label}</span></label>`).join('')}</div>
        </fieldset>
        <div class="sh-group"><label class="sh-lbl" for="sh-pw">Password</label>
          <div class="sh-pwrow"><input id="sh-pw" type="text" class="mono" autocomplete="off" spellcheck="false" value="${esc(info.password || newPassword())}" minlength="${MIN_PASSWORD}">
            <button type="button" class="sm" data-d="newpw" title="Generate another password">${ICON.refresh}New</button></div>
          <div class="sh-hint" data-d="pwhint">Visitors type it once; ${MIN_PASSWORD} characters or more.</div></div>
        <details class="sh-group sh-more"><summary>Webhooks: paths that skip the password</summary>
          <label class="sh-lbl" for="sh-open">One exact path or <code>/prefix/*</code> per line — for services like Stripe that can't type a password. <code>/*</code> isn't allowed.</label>
          <textarea id="sh-open" class="mono" rows="2" spellcheck="false" placeholder="/stripe/webhook"></textarea>
          ${info.openPathRisk ? `<div class="sh-warn" data-d="risk" hidden>${ICON.warn}<span>${esc(info.openPathRisk)}</span></div>
          <label class="modal-check" data-d="riskok" hidden><input type="checkbox" id="sh-riskok"><span><span class="ct">I understand — share with these open paths</span></span></label>` : ''}
        </details>
        <details class="sh-group sh-more"><summary>Good to know</summary>
          <ul class="sh-facts">
            <li>Cloudflare's quick tunnels carry up to 200 requests at a time and no Server-Sent Events.</li>
            <li>The app sees the visitor's address in the <code>Cf-Connecting-Ip</code> header — a hint for logs, not proof (local programs can send it too).</li>
            <li>Cloudflare decrypts the traffic on its way through, so it can see the pages and the password.</li>
            <li>Every file of the web root is shared, linked folders included — not only the pages you link to.</li>
            <li>The app's own logins and sessions still apply behind the password.</li>
            <li>Links to ${esc(info.host)} are rewritten to the public address; its aliases aren't reachable through the link.</li>
            <li>The first share downloads cloudflared (about 20–55 MB) into Mullion's folder. Your own <code>~/.cloudflared</code> isn't touched.</li>
          </ul>
        </details>
        <div class="sh-err" data-d="err" role="alert" hidden></div>
        <div class="modal-actions"><button type="button" data-d="cancel">Cancel</button><button type="submit" class="primary">${ICON.share}Share</button></div>`;
    }
    backdrop.appendChild(card);
    document.body.appendChild(backdrop);
    const prevFocus = document.activeElement;
    const q = k => card.querySelector(`[data-d="${k}"]`);
    const close = () => {
      document.removeEventListener('keydown', onKey, true);
      backdrop.classList.remove('show');
      setTimeout(() => backdrop.remove(), 180);
      if (prevFocus && prevFocus.focus) prevFocus.focus();
    };
    const onKey = e => {
      if (e.key === 'Escape') { e.preventDefault(); close(); }
      else if (e.key === 'Tab') {
        const f = Array.from(card.querySelectorAll('button, input, textarea, summary, select')).filter(x => !x.disabled && x.offsetParent);
        if (!f.length) return;
        if (e.shiftKey && document.activeElement === f[0]) { e.preventDefault(); f[f.length - 1].focus(); }
        else if (!e.shiftKey && document.activeElement === f[f.length - 1]) { e.preventDefault(); f[0].focus(); }
      }
    };
    document.addEventListener('keydown', onKey, true);
    backdrop.onclick = e => { if (e.target === backdrop) close(); };
    if (q('cancel')) q('cancel').onclick = close;
    const openPaths = () => (card.querySelector('#sh-open') ? card.querySelector('#sh-open').value.split('\n').map(s => s.trim()).filter(Boolean) : []);
    const syncRisk = () => {
      const on = openPaths().length > 0;
      if (q('risk')) q('risk').hidden = !on;
      if (q('riskok')) q('riskok').hidden = !on;
    };
    if (card.querySelector('#sh-open')) card.querySelector('#sh-open').oninput = syncRisk;
    if (q('newpw')) q('newpw').onclick = () => { const f = card.querySelector('#sh-pw'); f.value = newPassword(); f.focus(); f.select(); };
    const showErr = msg => { const e = q('err'); e.textContent = msg; e.hidden = !msg; };
    card.onsubmit = e => {
      e.preventDefault();
      if (info.refused) return close();
      const pw = card.querySelector('#sh-pw').value;
      if ([...pw].length < MIN_PASSWORD) { showErr(`The password needs at least ${MIN_PASSWORD} characters.`); card.querySelector('#sh-pw').focus(); return; }
      const open = openPaths();
      if (open.some(p => p === '/*' || p === '*')) { showErr('“/*” would open the whole site; list exact paths or a /prefix/* instead.'); return; }
      if (open.length && info.openPathRisk && !card.querySelector('#sh-riskok').checked) {
        showErr('Confirm the open paths first: on this site they open more than the paths themselves.');
        return;
      }
      const exp = card.querySelector('#sh-expok');
      if (exp && !exp.checked) { showErr('Confirm the files listed above first, or move them out of the web root.'); exp.focus(); return; }
      const minutes = +card.querySelector('input[name="sh-dur"]:checked').value;
      close();
      start(site, { site, minutes, password: pw, open, acceptRisk: !!(open.length && info.openPathRisk), acceptExposed: !!exp });
    };
    requestAnimationFrame(() => {
      backdrop.classList.add('show');
      const f = card.querySelector('input[name="sh-dur"]:checked') || card.querySelector('button[type="submit"]');
      if (f) f.focus();
    });
  }

  window.MullionShare = { mountHero, badge, open: openDialog, list: () => list.slice(), refresh: poll };
  // Pages drawn before this script loaded pick the badges up now.
  window.addEventListener('DOMContentLoaded', () => paintOverview());
})();
