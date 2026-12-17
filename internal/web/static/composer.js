// Flow editor: palette, draggable blocks, port-to-port connections, inspector,
// preview. All rules live on the server (POST /composer/api/validate is called
// after every change); this file only draws the flow and edits its JSON.
(function () {
  'use strict';

  const root = document.getElementById('composer');
  if (!root) return;

  const NS = 'http://www.w3.org/2000/svg';
  const W = 250, H = 86, PORT = 8, GAP = 100;

  const blocks = new Map(JSON.parse(root.dataset.blocks).map(b => [b.name, b]));
  const stored = root.dataset.flow ? JSON.parse(root.dataset.flow) : null;
  const wasLive = root.dataset.live === 'true';
  const flow = stored || { id: '', name: '', nodes: [], edges: [] };
  flow.nodes = flow.nodes || [];
  flow.edges = flow.edges || [];

  const $ = id => document.getElementById(id);
  const svg = $('svg'), surface = $('surface');

  // Flows made elsewhere (the seeded sample, hand-edited JSON) may have no
  // positions: lay those out in a row, in chain order.
  const perRow = Math.max(1, Math.floor((surface.clientWidth - 40) / (W + GAP)));
  flow.nodes.forEach((n, i) => {
    if (n.x === undefined && n.y === undefined) {
      n.x = 40 + (i % perRow) * (W + GAP);
      n.y = 60 + Math.floor(i / perRow) * (H + 80);
    }
  });
  let selected = null;      // {type: 'node'|'edge', key}
  let pending = null;       // node id whose output port was clicked
  let drag = null;
  let dirty = !stored;
  let problems = [];
  let sampleTouched = false;
  let timer = null;

  const el = (name, attrs, text) => {
    const e = document.createElementNS(NS, name);
    for (const k in attrs || {}) e.setAttribute(k, attrs[k]);
    if (text !== undefined) e.textContent = text;
    return e;
  };
  const html = (tag, props, text) => {
    const e = document.createElement(tag);
    Object.assign(e, props || {});
    if (text !== undefined) e.textContent = text;
    return e;
  };

  const spec = n => blocks.get(n.block);
  const node = id => flow.nodes.find(n => n.id === id);
  const edgeKey = e => e.from + '>' + e.to;

  // ---- model edits -------------------------------------------------------

  function changed() {
    dirty = true;
    seedSample();
    render();
    clearTimeout(timer);
    timer = setTimeout(validate, 250);
  }

  function addNode(blockName, x, y) {
    let i = flow.nodes.length + 1;
    while (node('n' + i)) i++;
    const pos = (x === undefined)
      ? { x: 40 + (flow.nodes.length % 4) * (W + 60), y: 40 + Math.floor(flow.nodes.length / 4) * (H + 70) }
      : { x: Math.max(0, Math.round(x - W / 2)), y: Math.max(0, Math.round(y - H / 2)) };
    flow.nodes.push({ id: 'n' + i, block: blockName, config: {}, ...pos });
    selected = { type: 'node', key: 'n' + i };
    changed();
  }

  function removeSelected() {
    if (!selected) return;
    if (selected.type === 'node') {
      flow.nodes = flow.nodes.filter(n => n.id !== selected.key);
      flow.edges = flow.edges.filter(e => e.from !== selected.key && e.to !== selected.key);
    } else {
      flow.edges = flow.edges.filter(e => edgeKey(e) !== selected.key);
    }
    selected = null;
    changed();
  }

  // Flows are linear, so a node has at most one outgoing and one incoming
  // connection: connecting replaces the old one rather than branching.
  function connect(from, to) {
    if (from === to) return;
    flow.edges = flow.edges.filter(e => e.from !== from && e.to !== to);
    flow.edges.push({ from, to });
    selected = { type: 'edge', key: from + '>' + to };
    changed();
  }

  // ---- drawing -----------------------------------------------------------

  function mismatch(e) {
    const a = node(e.from), b = node(e.to);
    if (!a || !b || !spec(a) || !spec(b)) return false;
    return spec(a).out !== spec(b).in;
  }

  function flagged() {
    const ids = new Set();
    for (const p of problems) for (const m of p.matchAll(/"([^"]+)"/g)) if (node(m[1])) ids.add(m[1]);
    return ids;
  }

  function render() {
    svg.replaceChildren();
    const defs = el('defs', {});
    defs.append(svgArrow());
    svg.append(defs);
    const bad = flagged();

    for (const e of flow.edges) {
      const a = node(e.from), b = node(e.to);
      if (!a || !b) continue;
      const x1 = a.x + W, y1 = a.y + H / 2, x2 = b.x, y2 = b.y + H / 2;
      let d, lx = (x1 + x2) / 2, ly = (y1 + y2) / 2 - 8;
      if (x2 < x1 + 40) {
        // The target sits left of (or under) the source, e.g. on the next row:
        // route out, down between the rows, back, and in, so it never loops.
        const ym = Math.max(a.y, b.y) > Math.min(a.y, b.y) + H ? (Math.min(a.y, b.y) + H + Math.max(a.y, b.y)) / 2 : Math.max(a.y, b.y) + H + 30;
        d = `M${x1} ${y1} L${x1 + 30} ${y1} L${x1 + 30} ${ym} L${x2 - 30} ${ym} L${x2 - 30} ${y2} L${x2} ${y2}`;
        lx = (x1 + x2) / 2; ly = ym - 6;
      } else {
        const dx = Math.max(60, (x2 - x1) / 2);
        d = `M${x1} ${y1} C${x1 + dx} ${y1} ${x2 - dx} ${y2} ${x2} ${y2}`;
      }
      const g = el('g', { class: 'ed-edge' + (mismatch(e) ? ' bad' : '') + (selected && selected.type === 'edge' && selected.key === edgeKey(e) ? ' sel' : '') });
      g.append(el('path', { d, class: 'ed-edge-hit' }), el('path', { d, class: 'ed-edge-line', 'marker-end': 'url(#ed-arrow)' }));
      const label = spec(a) && spec(a).out;
      if (label) g.append(el('text', { x: lx, y: ly, 'text-anchor': 'middle', class: 'ed-edge-label' }, label));
      g.addEventListener('click', ev => { ev.stopPropagation(); selected = { type: 'edge', key: edgeKey(e) }; pending = null; render(); inspect(); });
      svg.append(g);
    }

    for (const n of flow.nodes) {
      const s = spec(n);
      const kind = s ? s.kind : 'unknown';
      const g = el('g', { class: `ed-node canvas-${kind}` + (selected && selected.type === 'node' && selected.key === n.id ? ' sel' : '') + (bad.has(n.id) ? ' flag' : ''), transform: `translate(${n.x || 0} ${n.y || 0})` });
      g.append(el('rect', { width: W, height: H, rx: 12 }));
      g.append(el('text', { x: 14, y: 28, class: 'canvas-title' }, s ? s.name : n.block));
      g.append(el('text', { x: 14, y: 50, class: 'canvas-detail' }, s ? ((s.in || '') + (s.in && s.out ? ' → ' : '') + (s.out || '')) : 'unknown block'));
      g.append(el('text', { x: 14, y: 72, class: 'ed-node-id' }, n.id));
      if (s && s.in) {
        const p = el('circle', { cx: 0, cy: H / 2, r: PORT, class: 'ed-port in' + (pending ? ' ready' : '') });
        p.addEventListener('pointerdown', ev => ev.stopPropagation());
        p.addEventListener('click', ev => { ev.stopPropagation(); if (pending) { const f = pending; pending = null; connect(f, n.id); } });
        g.append(p);
      }
      if (s && s.out) {
        const p = el('circle', { cx: W, cy: H / 2, r: PORT, class: 'ed-port out' + (pending === n.id ? ' active' : '') });
        p.addEventListener('pointerdown', ev => ev.stopPropagation());
        p.addEventListener('click', ev => { ev.stopPropagation(); pending = pending === n.id ? null : n.id; render(); });
        g.append(p);
      }
      g.addEventListener('pointerdown', ev => {
        if (ev.button !== 0) return;
        const pt = toSvg(ev);
        drag = { id: n.id, dx: pt.x - (n.x || 0), dy: pt.y - (n.y || 0), moved: false };
        selected = { type: 'node', key: n.id };
        pending = null;
        inspect();
        render();
      });
      g.addEventListener('click', ev => ev.stopPropagation());
      svg.append(g);
    }
  }

  function svgArrow() {
    const m = el('marker', { id: 'ed-arrow', viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 8, markerHeight: 8, orient: 'auto-start-reverse' });
    m.append(el('path', { d: 'M0 0 10 5 0 10z', class: 'canvas-arrowhead' }));
    return m;
  }

  function toSvg(ev) {
    const r = svg.getBoundingClientRect();
    return { x: ev.clientX - r.left, y: ev.clientY - r.top };
  }

  svg.addEventListener('pointermove', ev => {
    if (!drag) return;
    const n = node(drag.id), pt = toSvg(ev);
    n.x = Math.max(0, Math.round(pt.x - drag.dx));
    n.y = Math.max(0, Math.round(pt.y - drag.dy));
    drag.moved = true;
    render();
  });
  const endDrag = () => { if (drag && drag.moved) changed(); drag = null; };
  svg.addEventListener('pointerup', endDrag);
  svg.addEventListener('pointerleave', endDrag);
  svg.addEventListener('click', () => { selected = null; pending = null; render(); inspect(); });

  document.addEventListener('keydown', ev => {
    if (ev.key === 'Escape') { pending = null; render(); }
    if ((ev.key === 'Delete' || ev.key === 'Backspace') && !/^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement.tagName)) {
      ev.preventDefault();
      removeSelected();
    }
  });

  // ---- palette -----------------------------------------------------------

  function buildPalette() {
    const host = $('palette');
    for (const kind of ['source', 'mapper', 'target']) {
      const list = [...blocks.values()].filter(b => b.kind === kind);
      if (!list.length) continue;
      host.append(html('h3', { className: 'ed-kind' }, kind + 's'));
      for (const b of list) {
        const item = html('div', { className: `ed-palette-item canvas-${kind}`, draggable: true, tabIndex: 0 });
        item.append(html('strong', {}, b.name), html('small', {}, (b.in || '') + (b.in && b.out ? ' → ' : '') + (b.out || '')));
        item.addEventListener('dragstart', ev => ev.dataTransfer.setData('text/plain', b.name));
        item.addEventListener('click', () => addNode(b.name));
        item.addEventListener('keydown', ev => { if (ev.key === 'Enter') addNode(b.name); });
        host.append(item);
      }
    }
  }

  surface.addEventListener('dragover', ev => ev.preventDefault());
  surface.addEventListener('drop', ev => {
    ev.preventDefault();
    const name = ev.dataTransfer.getData('text/plain');
    if (!blocks.has(name)) return;
    const pt = toSvg(ev);
    addNode(name, pt.x, pt.y);
  });

  // ---- inspector ---------------------------------------------------------

  function inspect() {
    const host = $('inspector');
    host.replaceChildren();
    if (!selected) { host.append(html('p', { className: 'ed-hint' }, 'Select a block or a connection.')); return; }

    if (selected.type === 'edge') {
      const [from, to] = selected.key.split('>');
      host.append(html('p', {}, `Connection ${from} → ${to}`));
      const e = flow.edges.find(x => edgeKey(x) === selected.key);
      if (e && mismatch(e)) host.append(html('p', { className: 'ed-error' }, 'Port types differ, so the server will reject this connection.'));
      host.append(button('Remove connection', removeSelected, 'danger'));
      return;
    }

    const n = node(selected.key), s = n && spec(n);
    if (!n) return;
    host.append(html('p', {}, s ? s.name : n.block));
    host.append(html('p', { className: 'ed-hint' }, s ? `${s.kind}${s.system ? ' · ' + s.system : ''}` : 'This block is not registered.'));
    const fields = (s && s.config) || [];
    if (!fields.length) host.append(html('p', { className: 'ed-hint' }, 'This block has no settings.'));
    for (const f of fields) {
      const label = html('label', {}, (f.label || f.name) + (f.required ? ' *' : ''));
      const input = html('input', { value: (n.config && n.config[f.name]) || '' });
      input.addEventListener('input', () => { n.config = n.config || {}; n.config[f.name] = input.value; changed(); });
      label.append(input);
      host.append(label);
    }
    host.append(button('Remove block', removeSelected, 'danger'));
  }

  function button(text, fn, cls) {
    const b = html('button', { type: 'button', className: cls || '' }, text);
    b.addEventListener('click', fn);
    return b;
  }

  // ---- server calls ------------------------------------------------------

  async function api(method, url, body) {
    const res = await fetch(url, { method, headers: { 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) });
    return res.json();
  }

  const payload = () => ({ ...flow, id: $('flow-id').value.trim(), name: $('flow-name').value.trim() });

  async function validate() {
    try {
      problems = (await api('POST', '/composer/api/validate', payload())).problems || [];
    } catch (e) {
      problems = ['could not reach the server: ' + e.message];
    }
    showProblems();
    render();
  }

  function showProblems() {
    const box = $('problems');
    box.replaceChildren();
    box.hidden = problems.length === 0;
    if (problems.length) {
      box.append(html('strong', {}, `${problems.length} problem${problems.length > 1 ? 's' : ''}: `));
      const ul = html('ul');
      for (const p of problems) ul.append(html('li', {}, p));
      box.append(ul);
    }
    const s = $('status');
    if (!problems.length && !dirty && wasLive) { s.textContent = 'live'; s.className = 'chip chip-live'; }
    else if (!problems.length) { s.textContent = dirty ? 'valid · unsaved' : 'valid'; s.className = 'chip chip-ok'; }
    else { s.textContent = dirty ? 'draft · unsaved' : 'draft'; s.className = 'chip chip-draft'; }
  }

  $('save').addEventListener('click', async () => {
    const res = await api('PUT', '/composer/api/flows', payload());
    if (res.error) { problems = [res.error]; showProblems(); return; }
    problems = res.problems || [];
    if (!res.saved) { showProblems(); return; } // refused, e.g. the id belongs to a built-in workflow
    dirty = false;
    // Reload when the page's server-rendered parts (Poll Now, status) change.
    if (!stored || res.live !== wasLive || location.pathname !== res.url) { location.assign(res.url); return; }
    showProblems();
    render();
  });

  const del = $('delete');
  if (del) del.addEventListener('click', async () => {
    if (!confirm(`Delete flow ${flow.id}? Its run history is kept.`)) return;
    await api('DELETE', '/composer/api/flows/' + encodeURIComponent(flow.id));
    location.assign('/composer');
  });

  $('preview').addEventListener('click', async () => {
    const out = $('preview-out');
    out.replaceChildren(html('p', { className: 'ed-hint' }, 'Running…'));
    const res = await api('POST', '/composer/api/preview', { flow: payload(), payload: $('sample').value });
    out.replaceChildren();
    if (res.problems) { out.append(html('p', { className: 'ed-error' }, 'Fix the flow first: ' + res.problems.join('; '))); return; }
    if (res.error) { out.append(html('p', { className: 'ed-error' }, res.error)); return; }
    for (const [title, text] of [['Canonical', res.canonical], ['Target', res.target], ['Idempotency key', res.key]]) {
      out.append(html('h3', { className: 'ed-kind' }, title), html('pre', {}, text));
    }
  });

  $('sample').addEventListener('input', () => { sampleTouched = true; });

  // Prefill the sample from the source block's example record.
  function seedSample() {
    if (sampleTouched) return;
    const src = flow.nodes.map(spec).find(s => s && s.kind === 'source' && s.sample);
    if ($('sample').value === '' && src) $('sample').value = src.sample;
  }

  // ---- boot --------------------------------------------------------------

  $('flow-id').value = flow.id || '';
  $('flow-name').value = flow.name || '';
  if (stored) $('flow-id').readOnly = true; // renaming would orphan the stored flow
  for (const id of ['flow-id', 'flow-name']) $(id).addEventListener('input', () => { dirty = true; clearTimeout(timer); timer = setTimeout(validate, 250); });
  buildPalette();
  render();
  inspect();
  seedSample();
  validate();
})();
