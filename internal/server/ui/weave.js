/* logweave weave: one thread per source across time. Each bucket's lines
   rise from the thread, warnings and worse sit on top as red knots, and a
   drag across the threads picks a time range. */
(function () {
  "use strict";

  const NS = "http://www.w3.org/2000/svg";
  const el = (name, attrs, text) => {
    const e = document.createElementNS(NS, name);
    for (const k in attrs) e.setAttribute(k, attrs[k]);
    if (text != null) e.textContent = text;
    return e;
  };
  const r1 = (v) => Math.round(v * 10) / 10;

  function clock(t, span) {
    const d = new Date(t);
    const hm = d.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" });
    if (span > 2 * 86400e3) return d.toLocaleDateString("en-GB", { day: "numeric", month: "short" }) + " " + hm;
    if (span < 10 * 60e3) return d.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
    return hm;
  }

  /* draw renders a histogram from /api/histogram into host. colour maps a
     source to its colour class; brushed is called with (from, to) times
     after a drag, or (null, null) after a double click. */
  function draw(host, h, colour, brushed) {
    const W = 1200, L = 132, R = 8, laneH = 24, top = 4;
    const lanes = h.lanes.filter((l) => l.count.some((n) => n > 0));
    const H = top + lanes.length * laneH + 22;
    const n = h.total.length || 1;
    const from = Date.parse(h.from), to = Date.parse(h.to);
    const span = Math.max(to - from, 1);
    const bw = (W - L - R) / n;
    let max = 1;
    for (const l of lanes) for (const c of l.count) max = Math.max(max, c);
    const scale = (c) => (c ? 2 + (Math.log(1 + c) / Math.log(1 + max)) * (laneH - 9) : 0);

    const svg = el("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "Lines per source over time; red marks are warnings and errors" });
    lanes.forEach((l, i) => {
      const base = top + (i + 1) * laneH - 4;
      const g = el("g", { class: colour(l.source) });
      g.appendChild(el("text", { x: 0, y: base - 3, class: "lane-name" }, l.source.length > 18 ? l.source.slice(0, 17) + "…" : l.source));
      g.appendChild(el("line", { x1: L, x2: W - R, y1: base, y2: base, class: "thread" }));
      let d = "";
      l.count.forEach((c, b) => {
        if (!c) return;
        const h2 = scale(c);
        d += `M${r1(L + b * bw)} ${base}h${r1(Math.max(bw - 0.6, 0.6))}v${-r1(h2)}h${-r1(Math.max(bw - 0.6, 0.6))}z`;
      });
      g.appendChild(el("path", { d, class: "tick" }));
      l.bad.forEach((c, b) => {
        if (!c) return;
        const knot = el("circle", { cx: r1(L + (b + 0.5) * bw), cy: r1(base - scale(l.count[b]) - 3), r: r1(Math.min(1.4 + Math.log(1 + c) * 0.7, 4)), class: "bad" });
        knot.appendChild(el("title", {}, `${l.source}: ${c} warnings or worse`));
        g.appendChild(knot);
      });
      svg.appendChild(g);
    });
    const axisY = top + lanes.length * laneH + 2;
    svg.appendChild(el("line", { x1: L, x2: W - R, y1: axisY, y2: axisY, class: "axis" }));
    for (let k = 0; k <= 6; k++) {
      const x = L + ((W - L - R) * k) / 6;
      const anchor = k === 0 ? "start" : k === 6 ? "end" : "middle";
      svg.appendChild(el("text", { x: r1(x), y: axisY + 14, "text-anchor": anchor }, clock(from + (span * k) / 6, span)));
    }

    // Brushing.
    const band = el("rect", { y: 0, height: axisY, class: "brush", visibility: "hidden" });
    svg.appendChild(band);
    const toX = (ev) => {
      const box = svg.getBoundingClientRect();
      return Math.max(L, Math.min(W - R, ((ev.clientX - box.left) / box.width) * W));
    };
    const toTime = (x) => from + ((x - L) / (W - L - R)) * span;
    let start = null;
    svg.addEventListener("pointerdown", (ev) => {
      start = toX(ev);
      svg.setPointerCapture(ev.pointerId);
      band.setAttribute("x", start);
      band.setAttribute("width", 0);
      band.setAttribute("visibility", "visible");
    });
    svg.addEventListener("pointermove", (ev) => {
      if (start == null) return;
      const x = toX(ev);
      band.setAttribute("x", Math.min(start, x));
      band.setAttribute("width", Math.abs(x - start));
    });
    svg.addEventListener("pointerup", (ev) => {
      if (start == null) return;
      const x = toX(ev);
      const a = Math.min(start, x), b = Math.max(start, x);
      start = null;
      band.setAttribute("visibility", "hidden");
      if (b - a > 4) brushed(new Date(toTime(a)), new Date(toTime(b)));
    });
    svg.addEventListener("dblclick", () => brushed(null, null));
    host.replaceChildren(svg);
    return lanes.length;
  }

  window.Weave = { draw, clock };
})();
