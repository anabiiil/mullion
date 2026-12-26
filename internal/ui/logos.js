/* Mullion logos — turns a key (a framework, database engine or tool) into
   its real logo. The catalogue (window.MullionLogoData: key → {f: file})
   is written in front of this file by logos.go; the SVGs are served from
   /logos/ and embedded in the binary.

     MullionLogos.has(key)       is there a logo for this key?
     MullionLogos.img(key, cls)  '<img>' markup, or '' when there is none
     MullionLogos.site(site)     the key for a site: a linked admin tool's
                                 own logo, else the framework it uses
     MullionLogos.engine(kind, label)
                                 'mysql' → 'mariadb' when the engine is MariaDB
     MullionLogos.glyph(key)     {color, html}: the mark for a key that has
                                 no logo (Slim, a static site, an unknown
                                 project) — a monogram or a small icon
     MullionLogos.set(el, key, fallbackHTML)
                                 puts a key's logo into el (or fallbackHTML
                                 when there is none)
     MullionLogos.fill(root)     fills every [data-logo="key"] under root

   Logos beside a visible name are decorative: empty alt, aria-hidden.
   index.html defines a do-nothing stand-in for this object, so the panel
   still works (with plain tiles) if this file fails to load. */
window.MullionLogos = (() => {
  const data = window.MullionLogoData || {};
  // Sites Mullion links itself for an admin tool, by site name. A project
  // a user happens to call "laravel" must not borrow a logo, so only these.
  const TOOL_SITES = { phpmyadmin: 'phpmyadmin', adminer: 'adminer' };
  // The kinds with no logo. Keep in step with noLogo in logos_test.go.
  const GLYPHS = {
    slim: ['#74a045', 'S'],
    static: ['var(--muted)', '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/></svg>'],
    unknown: ['var(--faint)', '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>'],
  };
  const has = key => Object.prototype.hasOwnProperty.call(data, key);
  const img = (key, cls) => {
    if (!has(key)) return '';
    return '<img class="logo' + (cls ? ' ' + cls : '') + '" src="/logos/' + data[key].f +
      '.svg" alt="" aria-hidden="true" draggable="false">';
  };
  const engine = (kind, label) => kind === 'mysql' && /^mariadb/i.test(label || '') ? 'mariadb' : kind;
  const site = x => {
    const own = x && TOOL_SITES[x.name];
    if (own && has(own)) return own;
    return x && x.detect ? x.detect.icon : 'unknown';
  };
  const glyph = key => {
    const g = GLYPHS[key] || GLYPHS.unknown;
    return { color: g[0], html: g[1] };
  };
  const set = (el, key, fallbackHTML) => {
    if (!el) return;
    const want = has(key) ? key : '';
    if (el.dataset.logo === want && el.firstChild) return; // repainting an unchanged logo would flicker
    el.dataset.logo = want;
    el.innerHTML = want ? img(want) : (fallbackHTML || '');
  };
  const fill = root => (root || document).querySelectorAll('[data-logo]').forEach(el => set(el, el.dataset.logo));
  return { has, img, engine, site, glyph, set, fill };
})();
