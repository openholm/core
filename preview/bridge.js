// Openholm preview bridge: the only channel between a preview page and the admin framing it (origin on the script tag).
// Out: openholm-ready {marks}, openholm-select {block, field?}, openholm-field {field}, openholm-scroll {y}, openholm-action {action, block}.
// In: openholm-highlight {block, label, actions} (false: label only), openholm-scroll-to {y}.
(function () {
  "use strict";
  var me = document.currentScript;
  var admin = me && me.getAttribute("data-admin-origin");
  var host = window.parent;
  if (!admin || host === window) return;
  var send = function (m) { host.postMessage(m, admin); };
  var ACCENT = "#4CC3CB";
  var lit = [], hovered = [], sel = null, K = "[data-openholm-block]";

  // A block wrapper is display:contents, so outlines go on its children.
  function kids(b) {
    var out = [];
    for (var c = b && b.firstElementChild; c; c = c.nextElementSibling) out.push(c);
    return out;
  }
  function paint(els, outline, offset) {
    els.forEach(function (el) { el.style.outline = outline; el.style.outlineOffset = outline ? offset : ""; });
  }
  function up(e, q) { return e.target instanceof Element ? e.target.closest(q) : null; }
  // The block of the entry a mark stands for: a block of a global block is marked "<reference id>-<its own id>" (a
  // stored block id has no dash), and stands for the reference.
  function blockOf(el) {
    var v = el.getAttribute("data-openholm-block") || "", at = v.indexOf("-");
    return at < 0 ? v : v.slice(0, at);
  }
  // Every mark of block id: one, or each block a global block placed.
  function findAll(id) {
    var all = document.querySelectorAll(K), out = [];
    for (var i = 0; i < all.length; i++) if (blockOf(all[i]) === id) out.push(all[i]);
    return out;
  }
  function find(id) { return findAll(id)[0] || null; }

  // The selected block's tag; a closed shadow root keeps page styles off.
  var tagHost = document.createElement("div");
  var tag = document.createElement("div");
  tag.style.cssText = "position:absolute;z-index:2147483647;display:none;align-items:center;gap:2px;height:26px;" +
    "box-sizing:border-box;padding:2px 2px 2px 8px;background:" + ACCENT +
    ";color:#0B1F20;font:600 12px/16px system-ui,sans-serif";
  var name = document.createElement("span");
  name.style.paddingRight = "6px";
  tag.appendChild(name);
  var NS = "http://www.w3.org/2000/svg", buttons = [];
  [
    ["insert-above", "Insert block above", "M5 12h14M12 5v14"],
    ["move", "Move", "M9 5h.01M9 12h.01M9 19h.01M15 5h.01M15 12h.01M15 19h.01"],
    ["delete", "Delete block", "M3 6h18M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"]
  ].forEach(function (a) {
    var b = document.createElement("button");
    b.type = "button";
    b.title = a[1];
    b.setAttribute("aria-label", a[1]);
    b.style.cssText = "display:flex;align-items:center;justify-content:center;width:22px;height:22px;padding:0;" +
      "border:0;border-radius:4px;background:rgba(0,0,0,.08);color:inherit;cursor:pointer";
    var svg = document.createElementNS(NS, "svg"), path = document.createElementNS(NS, "path");
    var attrs = { viewBox: "0 0 24 24", width: "14", height: "14", fill: "none", stroke: "currentColor", "stroke-width": "2", "stroke-linecap": "round" };
    for (var k in attrs) svg.setAttribute(k, attrs[k]);
    path.setAttribute("d", a[2]);
    svg.appendChild(path);
    b.appendChild(svg);
    b.addEventListener("click", function (e) {
      e.preventDefault();
      if (sel) send({ kind: "openholm-action", action: a[0], block: sel });
    });
    tag.appendChild(b);
    buttons.push(b);
  });
  tagHost.attachShadow({ mode: "closed" }).appendChild(tag);

  // On the top edge of the block's first child: above it if there is room.
  function place() {
    var first = sel && find(sel);
    first = first && first.firstElementChild;
    if (!first) { tag.style.display = "none"; return; }
    var r = first.getBoundingClientRect(), y = r.top + window.scrollY, out = y >= 26;
    tag.style.left = r.left + window.scrollX + "px";
    tag.style.top = (out ? y - 26 : y) + "px";
    tag.style.borderRadius = out ? "6px 6px 0 0" : "0 0 6px 0";
    tag.style.display = "flex";
  }

  function highlight(id, label, actions) {
    buttons.forEach(function (x) { x.style.display = actions ? "flex" : "none"; });
    paint(lit.concat(hovered), "", "");
    lit = hovered = [];
    var bs = findAll(id), b = bs[0];
    sel = b ? id : null;
    if (b) {
      lit = [].concat.apply([], bs.map(kids));
      paint(lit, "2px solid " + ACCENT, "0");
      name.textContent = label.slice(0, 64);
      if (!tagHost.parentNode) document.body.appendChild(tagHost);
    }
    place();
  }
  window.addEventListener("resize", place);

  // Dashed outline on the block under the pointer unless selected.
  document.addEventListener("mouseover", function (e) {
    var b = up(e, K);
    var els = b && blockOf(b) !== sel ? kids(b) : [];
    if (els[0] === hovered[0]) return;
    paint(hovered, "", "");
    hovered = els;
    paint(hovered, "1px dashed #8B8478", "2px");
  });

  // Clicks (middle too) and forms never navigate away; a click in a block selects it in the editor, with the field it
  // hit (a mark of its own, not of a block around it); a mark outside the blocks is a field of the entry.
  function click(e) {
    var b = up(e, K), f = up(e, "[data-openholm-field]");
    if (b || f || up(e, "a[href]")) e.preventDefault();
    if (e.type != "click" || !(b || f)) return;
    var m = b ? { kind: "openholm-select", block: blockOf(b) } : { kind: "openholm-field" };
    if (f && (!b || b.contains(f))) m.field = f.getAttribute("data-openholm-field");
    send(m);
  }
  document.addEventListener("click", click, true);
  document.addEventListener("auxclick", click, true);
  document.addEventListener("submit", function (e) { e.preventDefault(); }, true);

  var timer = 0;
  window.addEventListener("scroll", function () {
    if (timer) return;
    timer = setTimeout(function () {
      timer = 0;
      send({ kind: "openholm-scroll", y: Math.round(window.scrollY) });
    }, 200);
  }, { passive: true });

  // Only the admin window at its origin, only these two shapes.
  window.addEventListener("message", function (e) {
    if (e.origin !== admin || e.source !== host) return;
    var d = e.data;
    if (!d || typeof d !== "object") return;
    var n = Object.keys(d).length;
    if (d.kind === "openholm-highlight" && n === 4 && typeof d.block === "string" && typeof d.label === "string" && typeof d.actions === "boolean") highlight(d.block, d.label, d.actions);
    else if (d.kind === "openholm-scroll-to" && n === 2 && typeof d.y === "number" && isFinite(d.y)) window.scrollTo(0, d.y);
  });

  // marks: how many blocks are marked (0: the theme renders blocks without marks).
  window.addEventListener("load", function () {
    place();
    send({ kind: "openholm-ready", marks: document.querySelectorAll(K).length });
  });
})();
