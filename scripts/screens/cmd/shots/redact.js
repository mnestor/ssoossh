// Rewrites every visible string on the page with PAIRS ({from, to, word}),
// the same rules as local.Apply. The capture tool checks the result.
(pairs) => {
  const esc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const rules = pairs
    .filter((p) => p.from && p.from !== p.to)
    .map((p) =>
      p.word
        ? { re: new RegExp('(^|[^A-Za-z0-9])' + esc(p.from) + '(?=$|[^A-Za-z0-9])', 'g'), to: '$1' + p.to.replace(/\$/g, '$$$$') }
        : { from: p.from, to: p.to },
    );
  const fix = (s) => {
    for (const r of rules) s = r.re ? s.replace(r.re, r.to) : s.split(r.from).join(r.to);
    return s;
  };
  const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n; (n = walk.nextNode()); ) {
    const v = fix(n.nodeValue);
    if (v !== n.nodeValue) n.nodeValue = v;
  }
  for (const el of document.querySelectorAll('input, textarea')) {
    if (el.value) el.value = fix(el.value);
    if (el.placeholder) el.placeholder = fix(el.placeholder);
  }
  for (const el of document.querySelectorAll('[title]')) el.title = fix(el.title);
}
