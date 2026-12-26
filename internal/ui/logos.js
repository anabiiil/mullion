/* Mullion logos — turns a key (a framework, database engine or tool) into
   its real logo. The catalogue (window.MullionLogoData: key → {f: file}) is written in front of this file by
   logos.go; the SVGs are served from /logos/ and embedded in the binary.

     MullionLogos.has(key)       is there a logo for this key?
     MullionLogos.img(key, cls)  '<img>' markup, or '' when there is none
     MullionLogos.site(site)     the key for a site: a linked admin tool's
                                 own logo, else the framework it uses
     MullionLogos.engine(kind, label)
                                 'mysql' → 'mariadb' when the engine is MariaDB
     MullionLogos.fill(root)     fills every [data-logo="key"] under root
     MullionLogos.set(el, key)   puts a key's logo into el

   Logos beside a visible name are decorative: empty alt, aria-hidden. */
window.MullionLogos = (() => {
  const data = window.MullionLogoData || {};
  // Sites Mullion links itself for an admin tool, by site name. A project
  // a user happens to call "laravel" must not borrow a logo, so only these.
  const TOOL_SITES = { phpmyadmin: 'phpmyadmin', adminer: 'adminer' };
  const has = key => Object.prototype.hasOwnProperty.call(data, key);
  const img = (key, cls) => {
    if (!has(key)) return '';
    const e = data[key];
    return '<img class="logo' + (cls ? ' ' + cls : '') + '" src="/logos/' + e.f +
      '.svg" alt="" aria-hidden="true" draggable="false">';
  };
  const engine = (kind, label) => kind === 'mysql' && /^mariadb/i.test(label || '') ? 'mariadb' : kind;
  const site = x => {
    const own = x && TOOL_SITES[x.name];
    if (own && has(own)) return own;
    return x && x.detect ? x.detect.icon : 'unknown';
  };
  const set = (el, key) => {
    if (!el || (el.dataset.logo === key && el.firstChild)) return; // repainting an unchanged logo would flicker
    el.dataset.logo = key;
    el.innerHTML = img(key);
  };
  const fill = root => (root || document).querySelectorAll('[data-logo]').forEach(el => set(el, el.dataset.logo));
  return { has, img, engine, site, set, fill };
})();
