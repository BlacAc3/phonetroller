'use strict';
/* Xbox and PS4 mode: a whole controller on screen, and the editor for arranging it.
 *
 * Positions are in "units", one unit being the shorter side of the screen, measured
 * from an edge, so the default layout suits any phone shape. What you move yourself is
 * saved per controller as a fraction of the screen. */
function createPad(root, bar, onChange) {
  const SHAPES = {
    cross: '<path d="M6 6 18 18M18 6 6 18"/>', circle: '<circle cx="12" cy="12" r="7.500"/>',
    square: '<path d="M5.500 5.500h13v13h-13z"/>', triangle: '<path d="M12 4.500 20 18.500H4z"/>',
  };
  const shape = name => `<svg viewBox="0 0 24 24" aria-hidden="true">${SHAPES[name]}</svg>`;
  // id: [side, x, y, width, height]; side l/r measures x from that edge, c from the middle
  const COMMON = {
    l2: ['l', .17, .10, .26, .15], l1: ['l', .46, .10, .26, .13],
    r2: ['r', .17, .10, .26, .15], r1: ['r', .46, .10, .26, .13],
    north: ['r', .27, .32, .16, .16], south: ['r', .27, .59, .16, .16],
    west: ['r', .405, .455, .16, .16], east: ['r', .135, .455, .16, .16],
    rs: ['r', .62, .77, .38, .38], l3: ['l', .12, .88, .14, .14], r3: ['r', .12, .88, .14, .14],
    select: ['c', -.15, .36, .13, .13], home: ['c', 0, .36, .13, .13], start: ['c', .15, .36, .13, .13],
  };
  const KINDS = {
    xbox: {
      slots: {...COMMON, ls: ['l', .27, .46, .40, .40], dpad: ['l', .62, .77, .38, .38]},
      faces: {l1: 'LB', l2: 'LT', r1: 'RB', r2: 'RT', l3: 'LS', r3: 'RS', south: 'A', east: 'B', west: 'X', north: 'Y', select: 'View', home: 'Guide', start: 'Menu'},
      colors: {south: '#3fb573', east: '#e2553d', west: '#5b9be6', north: '#f4c430'},
    },
    ps4: {
      slots: {...COMMON, dpad: ['l', .27, .45, .38, .38], ls: ['l', .62, .77, .38, .38]},
      faces: {l1: 'L1', l2: 'L2', r1: 'R1', r2: 'R2', l3: 'L3', r3: 'R3', south: shape('cross'), east: shape('circle'), west: shape('square'), north: shape('triangle'), select: 'Share', home: 'PS', start: 'Options'},
      colors: {south: '#8fb4ea', east: '#ee7f7f', west: '#e59ac8', north: '#5fc9a8'},
    },
  };
  const NAMES = {ls: 'Left stick', rs: 'Right stick', dpad: 'D-pad', south: 'Bottom button', east: 'Right button', west: 'Left button', north: 'Top button'};
  const MIN = .5, MAX = 2;

  let kind = null, editing = false, picked = null, grouped = true;
  let layout = {};                      // id -> {x, y, s}, only what the user changed
  const parts = new Map();              // id -> {el, fingers: Map(pointerId -> [x, y])}
  const sticks = {ls: [0, 0], rs: [0, 0]}, origin = {};   // origin: where the thumb landed
  const limit = (v, lo, hi) => Math.max(lo, Math.min(Math.max(lo, hi), v));

  // ---- Layout
  const store = () => 'tiltwheel.layout.' + kind;
  function load() {
    layout = {};
    try {
      const saved = JSON.parse(localStorage[store()] || '{}');
      for (const id in KINDS[kind].slots) {
        const p = saved[id];
        if (p && [p.x, p.y, p.s].every(Number.isFinite)) layout[id] = {x: p.x, y: p.y, s: limit(p.s, MIN, MAX)};
      }
    } catch {}
  }
  const save = () => { try { localStorage[store()] = JSON.stringify(layout) } catch {} };
  function spot(id) {                   // centre as a fraction of the screen, and scale
    if (layout[id]) return layout[id];
    const [side, x, y] = KINDS[kind].slots[id], w = root.clientWidth, h = root.clientHeight, u = Math.min(w, h);
    return {x: (side === 'l' ? x * u : side === 'r' ? w - x * u : w / 2 + x * u) / w, y: y * u / h, s: 1};
  }
  function place(id) {
    const {el} = parts.get(id), {x, y, s} = spot(id), [, , , sw, sh] = KINDS[kind].slots[id];
    const W = root.clientWidth, H = root.clientHeight, u = Math.min(W, H), w = sw * u * s, h = sh * u * s;
    Object.assign(el.style, {width: w + 'px', height: h + 'px', fontSize: limit(h * .34, 10, 30) + 'px',
      left: limit(x * W, w / 2, W - w / 2) - w / 2 + 'px', top: limit(y * H, h / 2, H - h / 2) - h / 2 + 'px'});
  }
  const placeAll = () => { if (kind && root.clientWidth) for (const id of parts.keys()) place(id) };
  new ResizeObserver(placeAll).observe(root);

  // ---- Playing
  function press(id, ev, on) {
    const {el, fingers} = parts.get(id);
    if (on) fingers.set(ev.pointerId, [ev.clientX, ev.clientY]); else fingers.delete(ev.pointerId);
    el.classList.toggle('on', fingers.size > 0);
    if (sticks[id]) {
      const size = el.offsetWidth, reach = size * .36, at = [...fingers.values()].pop();
      let x = 0, y = 0;
      if (at) {
        // The stick slides under the thumb, so landing a little off centre does not steer.
        if (!origin[id]) {
          const r = el.getBoundingClientRect();
          let ox = at[0] - r.left - size / 2, oy = at[1] - r.top - size / 2;
          const k = Math.min(1, reach * .5 / (Math.hypot(ox, oy) || 1));
          origin[id] = {cx: r.left + size / 2 + ox * k, cy: r.top + size / 2 + oy * k};
          el.style.translate = `${ox * k}px ${oy * k}px`;
        }
        x = (at[0] - origin[id].cx) / reach; y = (at[1] - origin[id].cy) / reach;
        const far = Math.hypot(x, y);
        if (far > 1) { x /= far; y /= far }
      } else settle(id);
      sticks[id] = [x, y];
      knob(id, x, y);
    }
    onChange();
  }
  const settle = id => { delete origin[id]; parts.get(id).el.style.translate = '' };
  const knob = (id, x, y) => { const p = parts.get(id); p.el.firstChild.style.transform = `translate(${x * 72}%,${y * 72}%)` };
  function directions() {               // eight ways, so a thumb can roll between them
    const {el, fingers} = parts.get('dpad'), out = new Set(), r = el.getBoundingClientRect();
    for (const [px, py] of fingers.values()) {
      const x = (px - r.left) / r.width - .5, y = (py - r.top) / r.height - .5, far = Math.hypot(x, y);
      if (far < .08) continue;
      if (Math.abs(x) > far * .383) out.add(x < 0 ? 'left' : 'right');
      if (Math.abs(y) > far * .383) out.add(y < 0 ? 'up' : 'down');
    }
    return out;
  }
  /** What to send. `tilt` (-1..1) steers the left stick while no thumb is on it. */
  function read(tilt) {
    const down = id => parts.get(id).fingers.size > 0, dirs = directions();
    const arrows = parts.get('dpad').el.querySelectorAll('[data-d]');
    for (const a of arrows) a.classList.toggle('lit', dirs.has(a.dataset.d));
    let [x, y] = sticks.ls;
    if (tilt != null && !down('ls')) { x = tilt; knob('ls', x, 0) }
    const buttons = [...parts.keys()].filter(id => !['ls', 'rs', 'dpad', 'l2', 'r2'].includes(id) && down(id));
    return {steer: x, ly: y, rx: sticks.rs[0], ry: sticks.rs[1], gas: +down('r2'), brake: +down('l2'), buttons: [...buttons, ...dirs]};
  }
  function release() {
    for (const [id, p] of parts) {
      p.fingers.clear(); p.el.classList.remove('on');
      if (sticks[id]) { sticks[id] = [0, 0]; settle(id); knob(id, 0, 0) }
    }
  }

  // ---- Arranging. Everything works on a list of controls, so the action buttons can
  // be handled as one: they keep their spacing when moved, and scale around their middle.
  const FACES = ['north', 'east', 'south', 'west'];
  const members = id => grouped && FACES.includes(id) ? FACES : [id];
  const sizeOf = id => { const [, , , w, h] = KINDS[kind].slots[id], u = Math.min(root.clientWidth, root.clientHeight), {s} = spot(id); return [w * u * s, h * u * s] };
  function bounds(ids) {
    const b = {l: 1e9, t: 1e9, r: -1e9, b: -1e9};
    for (const id of ids) {
      const {x, y} = spot(id), [w, h] = sizeOf(id), cx = x * root.clientWidth, cy = y * root.clientHeight;
      b.l = Math.min(b.l, cx - w / 2); b.r = Math.max(b.r, cx + w / 2); b.t = Math.min(b.t, cy - h / 2); b.b = Math.max(b.b, cy + h / 2);
    }
    return b;
  }
  function shift(ids, dx, dy) {         // together, and never off the screen
    const b = bounds(ids), W = root.clientWidth, H = root.clientHeight;
    dx = limit(dx, -b.l, W - b.r); dy = limit(dy, -b.t, H - b.b);
    for (const id of ids) { const p = spot(id); layout[id] = {x: p.x + dx / W, y: p.y + dy / H, s: p.s} }
    ids.forEach(place);
  }
  function scale(ids, size) {           // `size` is the average size they should end up at
    const from = ids.map(id => ({...spot(id)})), mean = k => from.reduce((n, p) => n + p[k], 0) / from.length;
    const by = size / mean('s'), cx = mean('x'), cy = mean('y');
    ids.forEach((id, i) => { const p = from[i]; layout[id] = {x: cx + (p.x - cx) * by, y: cy + (p.y - cy) * by, s: limit(p.s * by, MIN, MAX)} });
    shift(ids, 0, 0);
  }
  const slider = bar.querySelector('input'), label = bar.querySelector('[data-name]'), amount = bar.querySelector('output');
  const reset = bar.querySelector('[data-do=reset]'), group = bar.querySelector('[data-do=group]');
  function pick(id) {
    picked = id;
    const ids = id ? members(id) : [], face = FACES.includes(id);
    for (const [other, p] of parts) p.el.classList.toggle('picked', ids.includes(other));
    label.textContent = !id ? 'All buttons' : ids.length > 1 ? 'Action buttons' : parts.get(id).el.getAttribute('aria-label');
    group.hidden = !face; reset.hidden = face;
    group.textContent = grouped ? 'Ungroup' : 'Group';
    const s = id ? ids.reduce((n, other) => n + spot(other).s, 0) / ids.length : 1;
    slider.value = Math.round(s * 100); amount.textContent = slider.value + '%';
  }
  slider.addEventListener('input', () => {
    const size = limit(slider.value / 100, MIN, MAX);
    if (picked) scale(members(picked), size);
    else for (const id of parts.keys()) if (members(id)[0] === id) scale(members(id), size);
    amount.textContent = slider.value + '%';
    save();
  });
  reset.addEventListener('click', () => { layout = {}; save(); placeAll(); pick(null) });
  group.addEventListener('click', () => { grouped = !grouped; pick(picked); api.onGroup?.(grouped) });
  root.addEventListener('pointerdown', ev => { if (editing && ev.target === root) pick(null) });
  function drag(id, ev) {
    const {el} = parts.get(id), ids = members(id);
    let moved = false, x = ev.clientX, y = ev.clientY;
    const from = ids.map(other => ({...spot(other)}));
    const move = e => {
      if (e.pointerId !== ev.pointerId) return;
      if (!moved && Math.hypot(e.clientX - x, e.clientY - y) < 4) return;
      moved = true;
      ids.forEach((other, i) => { layout[other] = {...from[i]} });     // always from the start, so
      shift(ids, e.clientX - x, e.clientY - y);                         // edges do not add up
    };
    const end = e => {
      if (e.pointerId !== ev.pointerId) return;
      el.removeEventListener('pointermove', move);
      for (const t of ['pointerup', 'pointercancel']) el.removeEventListener(t, end);
      bar.classList.remove('away');
      if (!moved) return;
      // Dropped behind the toolbar, it could not be picked up again: slide it out below.
      const b = bar.getBoundingClientRect(), top = root.getBoundingClientRect().top;
      const buried = ids.some(other => {
        const r = parts.get(other).el.getBoundingClientRect(), cx = r.left + r.width / 2;
        return cx > b.left && cx < b.right && r.top + r.height / 2 < b.bottom;
      });
      if (buried) shift(ids, 0, b.bottom + 4 - top - bounds(ids).t);
      save();
    };
    bar.classList.add('away');
    el.addEventListener('pointermove', move);
    for (const t of ['pointerup', 'pointercancel']) el.addEventListener(t, end);
  }

  function build() {
    root.textContent = ''; parts.clear(); root.dataset.kind = kind;
    const {slots, faces, colors} = KINDS[kind];
    for (const id in slots) {
      const el = document.createElement('div');
      el.className = `ctl ${sticks[id] ? 'stick' : id === 'dpad' ? 'dpad' : colors[id] ? 'face' : 'btn'}`;
      el.setAttribute('role', 'button');
      el.setAttribute('aria-label', NAMES[id] || faces[id]);
      el.dataset.id = id;
      if (colors[id]) el.style.setProperty('--c', colors[id]);
      el.innerHTML = sticks[id] ? '<i></i>' : id === 'dpad'
        ? `<svg viewBox="0 0 90 90" aria-hidden="true"><path class="base" d="M37 3h16q6 0 6 6v22h22q6 0 6 6v16q0 6-6 6H59v22q0 6-6 6H37q-6 0-6-6V59H9q-6 0-6-6V37q0-6 6-6h22V9q0-6 6-6z"/><circle class="dish" cx="45" cy="45" r="11"/><path data-d="up" d="M45 11l9 13H36z"/><path data-d="down" d="M45 79l9-13H36z"/><path data-d="left" d="M11 45l13-9v18z"/><path data-d="right" d="M79 45l-13-9v18z"/></svg>`
        : `<span>${faces[id]}</span>`;
      parts.set(id, {el, fingers: new Map()});
      el.addEventListener('pointerdown', ev => {
        el.setPointerCapture(ev.pointerId);
        if (editing) { pick(id); drag(id, ev); return }
        press(id, ev, true); navigator.vibrate?.(8);
      });
      if (sticks[id] || id === 'dpad')
        el.addEventListener('pointermove', ev => { if (parts.get(id).fingers.has(ev.pointerId)) press(id, ev, true) });
      for (const t of ['pointerup', 'pointercancel', 'lostpointercapture'])
        el.addEventListener(t, ev => { if (parts.get(id).fingers.has(ev.pointerId)) press(id, ev, false) });
      root.append(el);
    }
  }
  const api = {
    group(on) { grouped = on },
    kinds: Object.keys(KINDS), read, release,
    use(next, again) {             // again: pick up a layout that was just rearranged
      if (next === kind && !again) return; kind = next; sticks.ls = [0, 0]; sticks.rs = [0, 0]; load(); build(); placeAll();
    },
    edit(on) { editing = on; release(); root.classList.toggle('editing', on); pick(null); placeAll() },
  };
  return api;
}
