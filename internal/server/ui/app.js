/* logweave panel: the query, the weave, the stream of lines and the
   pages about fields and sources. */
(function () {
  "use strict";

  const $ = (s, r) => (r || document).querySelector(s);
  const esc = (s) => String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const pageEl = $("#page");
  const qEl = $("#q");

  const PAGES = {
    stream: { render: streamPage },
    fields: { render: fieldsPage },
    sources: { render: sourcesPage },
  };

  const state = { page: null, seq: 0, range: "1h", brush: null, live: true, colours: {}, rows: [], words: [], cursor: 0, more: false };

  /* ---------- token and API ---------- */
  const params = new URLSearchParams(location.search);
  let token = "";
  try {
    if (params.get("token")) sessionStorage.setItem("logweave-token", params.get("token"));
    token = sessionStorage.getItem("logweave-token") || "";
  } catch (e) {
    token = params.get("token") || "";
  }
  async function api(path) {
    const res = await fetch(path, { headers: token ? { Authorization: "Bearer " + token } : {} });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || res.status + " " + res.statusText);
    return data;
  }

  /* ---------- helpers ---------- */
  function colour(source) {
    if (!(source in state.colours)) state.colours[source] = "c" + (Object.keys(state.colours).length % 8);
    return state.colours[source];
  }
  function stamp(iso) {
    const d = new Date(iso);
    return d.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" }) + "." + String(d.getMilliseconds()).padStart(3, "0");
  }
  function longStamp(iso) {
    const d = new Date(iso);
    return d.toLocaleDateString("en-GB", { day: "numeric", month: "short" }) + " " + stamp(iso);
  }
  const num = (n) => Number(n || 0).toLocaleString("en-GB");
  function mark(text, words) {
    let out = esc(text);
    for (const w of words) {
      if (!w) continue;
      out = out.replace(new RegExp("(" + esc(w).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ")", "gi"), "<mark>$1</mark>");
    }
    return out;
  }
  function quote(v) {
    return /[\s"=<>~:]/.test(v) || v === "" ? JSON.stringify(v) : v;
  }
  function problem(msg) {
    $("#problem").textContent = msg || "";
    $("#problem").hidden = !msg;
    qEl.classList.toggle("bad", !!msg);
  }

  /* ---------- query state ----------
     What is typed, plus the time range buttons or a range picked on the
     weave. The address keeps the typed part, so a view can be shared. */
  function effective() {
    let q = qEl.value.trim();
    if (state.brush) q += ` since:${state.brush[0].toISOString()} until:${state.brush[1].toISOString()}`;
    else if (state.range) q += " since:" + state.range;
    return q.trim();
  }
  function addTerm(term, remove) {
    let parts = qEl.value.trim().split(/\s+(?=(?:[^"]*"[^"]*")*[^"]*$)/).filter(Boolean);
    if (remove) parts = parts.filter((p) => p !== remove);
    if (term && !parts.includes(term)) parts.push(term);
    qEl.value = parts.join(" ");
    commit();
  }
  function commit() {
    const h = "#/" + (state.page && state.page !== "stream" ? state.page : "") + (qEl.value.trim() ? "?q=" + encodeURIComponent(qEl.value.trim()) : "");
    if (location.hash !== h) location.hash = h;
    else render();
  }
  function showRange() {
    document.querySelectorAll("#range button").forEach((b) => b.classList.toggle("on", !state.brush && b.dataset.since === state.range));
  }
  document.querySelectorAll("#range button").forEach((b) => b.addEventListener("click", () => {
    state.range = b.dataset.since;
    state.brush = null;
    showRange();
    render();
  }));
  $("#ask").addEventListener("submit", (e) => { e.preventDefault(); commit(); });
  let typing = null;
  qEl.addEventListener("input", () => { clearTimeout(typing); typing = setTimeout(commit, 600); });
  document.addEventListener("keydown", (e) => {
    if (e.key === "/" && document.activeElement !== qEl) { e.preventDefault(); qEl.focus(); qEl.select(); }
    if (e.key === "Escape" && document.activeElement === qEl) qEl.blur();
  });
  $("#live").addEventListener("click", () => {
    state.live = !state.live;
    $("#live").setAttribute("aria-pressed", String(state.live));
    listen();
  });

  /* ---------- live updates ---------- */
  let es = null, weaveTimer = null;
  function listen() {
    if (es) { es.close(); es = null; }
    if (!state.live || state.page !== "stream" || state.brush) return;
    const p = new URLSearchParams({ q: effective() });
    if (token) p.set("token", token);
    es = new EventSource("/api/stream?" + p);
    es.addEventListener("records", (e) => {
      const recs = JSON.parse(e.data).reverse();
      prepend(recs);
      if (!weaveTimer) weaveTimer = setTimeout(() => { weaveTimer = null; drawWeave(); }, 4000);
    });
  }

  /* ---------- router ---------- */
  async function render() {
    const h = location.hash.replace(/^#\/?/, "");
    const [path, query] = h.split("?");
    const page = PAGES[path] ? path : "stream";
    const q = new URLSearchParams(query || "").get("q") || "";
    if (document.activeElement !== qEl || qEl.value.trim() !== q) qEl.value = q;
    state.page = page;
    const seq = ++state.seq;
    document.querySelectorAll(".tabs a").forEach((a) => a.classList.toggle("on", a.dataset.page === page));
    try {
      const html = await PAGES[page].render();
      if (seq !== state.seq) return;
      if (html != null) pageEl.innerHTML = html;
      if (PAGES[page].after) await PAGES[page].after();
      problem("");
    } catch (e) {
      if (seq !== state.seq) return;
      problem(e.message);
    }
    listen();
  }
  window.addEventListener("hashchange", render);

  /* ---------- stream ---------- */
  async function streamPage() {
    PAGES.stream.after = async () => {
      await drawWeave();
      await Promise.all([loadLines(), drawFacets()]);
    };
    return `<section class="weave"><div id="weave"></div><div class="weave-foot"><span id="weave-range"></span><span>drag across the threads to pick a time; double-click to let go</span></div></section>
      <div class="stream">
        <aside class="facets" id="facets"></aside>
        <section class="lines"><div class="lines-head"><span id="count"></span><span id="shown"></span></div><div class="rows" id="rows"></div><div id="tail"></div></section>
      </div>`;
  }
  async function drawWeave() {
    const host = $("#weave");
    if (!host) return;
    const h = await api("/api/histogram?n=160&q=" + encodeURIComponent(effective()));
    // Colours follow the order sources were first seen, empty lanes too,
    // so a source keeps its colour whatever the query.
    for (const l of h.lanes || []) colour(l.source);
    state.levels = {};
    for (const l in h.levels || {}) state.levels[l] = h.levels[l].reduce((a, b) => a + b, 0);
    if (!h.total) { host.innerHTML = `<p class="empty">Nothing in this range.</p>`; return; }
    window.Weave.draw(host, h, colour, (a, b) => {
      state.brush = a ? [a, b] : null;
      showRange();
      render();
    });
    const span = Date.parse(h.to) - Date.parse(h.from);
    $("#weave-range").textContent = `${window.Weave.clock(Date.parse(h.from), span)} – ${window.Weave.clock(Date.parse(h.to), span)}` + (state.brush ? "   (picked)" : "");
  }
  async function drawFacets() {
    const [srcs, fields] = await Promise.all([api("/api/sources"), api("/api/fields?scan=5000&top=5&q=" + encodeURIComponent(effective()))]);
    const typed = qEl.value;
    const sources = srcs.map((s) => {
      const off = typed.includes("-source:" + quote(s.name));
      return `<li class="${colour(s.name)}${off ? " off" : ""}" data-src="${esc(s.name)}"><span class="swatch"></span><span class="name">${esc(s.name)}</span><span class="n">${num(s.records)}</span></li>`;
    }).join("");
    const counts = state.levels || {};
    const levels = ["fatal", "error", "warn", "info", "debug"].map((l) => {
      return `<li data-level="${l}"><span class="swatch lb-${l}"></span><span class="name">${l}</span><span class="n">${num(counts[l])}</span></li>`;
    }).join("");
    const shown = fields.filter((f) => f.name !== "level" && f.name !== "source" && f.distinct > 1 && f.distinct < f.count && (!f.numeric || f.distinct <= 12)).slice(0, 7);
    const flist = shown.map((f) => `<div class="field"><b>${esc(f.name)}</b><ul>${f.top.map((t) => `<li data-term="${esc(f.name + "=" + quote(t.value))}"><span class="name">${esc(t.value || "(empty)")}</span><span class="n">${num(t.count)}</span></li>`).join("")}</ul></div>`).join("");
    $("#facets").innerHTML = `<h3>Sources</h3><ul>${sources}</ul><h3>At least</h3><ul>${levels}</ul><h3>Fields</h3>${flist || '<p class="empty">none</p>'}`;
    $("#facets").querySelectorAll("[data-src]").forEach((li) => li.addEventListener("click", () => {
      const t = "-source:" + quote(li.dataset.src);
      if (qEl.value.includes(t)) addTerm(null, t); else addTerm(t);
    }));
    $("#facets").querySelectorAll("[data-level]").forEach((li) => li.addEventListener("click", () => {
      const parts = qEl.value.split(/\s+/).filter((p) => p && !p.startsWith("level>="));
      qEl.value = parts.join(" ");
      addTerm("level>=" + li.dataset.level);
    }));
    $("#facets").querySelectorAll("[data-term]").forEach((li) => li.addEventListener("click", () => addTerm(li.dataset.term)));
  }
  async function loadLines(more) {
    const p = new URLSearchParams({ q: effective(), limit: "300" });
    if (more) p.set("before", state.cursor);
    const page = await api("/api/search?" + p);
    state.words = page.words;
    state.cursor = page.cursor || 0;
    state.more = page.more;
    if (!more) {
      state.rows = page.records;
      $("#rows").innerHTML = page.records.map(rowHTML).join("") || `<p class="empty">No lines match.</p>`;
      $("#count").textContent = `${num(page.matched)} matching lines`;
    } else {
      state.rows = state.rows.concat(page.records);
      $("#rows").insertAdjacentHTML("beforeend", page.records.map(rowHTML).join(""));
    }
    bindRows();
    $("#shown").textContent = `showing ${num(state.rows.length)}`;
    $("#tail").innerHTML = state.more ? `<button type="button" class="more-btn" id="older">older lines</button>` : "";
    if (state.more) $("#older").addEventListener("click", () => loadLines(true));
  }
  function rowHTML(r, fresh) {
    const first = r.msg.split("\n")[0];
    const extra = r.msg.includes("\n") ? ` <span class="more">+${r.msg.split("\n").length - 1} lines</span>` : "";
    const kv = Object.entries(r.fields || {}).slice(0, 6).map(([k, v]) => `${esc(k)}=${esc(v.length > 40 ? v.slice(0, 40) + "…" : v)}`).join(" ");
    return `<div class="row${fresh ? " fresh" : ""}" data-seq="${r.seq}"><time datetime="${esc(r.time)}">${stamp(r.time)}</time><span class="src ${colour(r.source)}">${esc(r.source)}</span><span class="lvl ${esc(r.level)}">${esc(r.level || "·")}</span><span class="msg">${mark(first, state.words)}${extra}${kv ? `  <span class="kv">${kv}</span>` : ""}</span></div>`;
  }
  function bindRows() {
    document.querySelectorAll("#rows .row:not([data-bound])").forEach((row) => {
      row.dataset.bound = "1";
      row.addEventListener("click", () => toggle(row));
    });
  }
  function prepend(recs) {
    const rows = $("#rows");
    if (!rows || !recs.length) return;
    if (rows.querySelector(".empty")) rows.innerHTML = "";
    rows.insertAdjacentHTML("afterbegin", recs.map((r) => rowHTML(r, true)).join(""));
    state.rows = recs.concat(state.rows);
    while (rows.children.length > 1500) rows.lastElementChild.remove();
    bindRows();
    const c = $("#count");
    const n = parseInt(c.textContent.replace(/\D/g, ""), 10) || 0;
    c.textContent = `${num(n + recs.length)} matching lines`;
  }
  function toggle(row) {
    const next = row.nextElementSibling;
    if (next && next.classList.contains("detail")) {
      next.remove();
      row.classList.remove("open");
      return;
    }
    const r = state.rows.find((x) => String(x.seq) === row.dataset.seq);
    if (!r) return;
    row.classList.add("open");
    const fields = [["time", longStamp(r.time) + (r.inferred ? "  (from the line before)" : "")], ["source", r.source], ["format", r.format], ["level", r.level || "-"], ["line", r.line]]
      .concat(Object.entries(r.fields || {}).sort());
    const d = document.createElement("div");
    d.className = "detail";
    d.innerHTML = `<table>${fields.map(([k, v]) => `<tr><td>${esc(k)}</td><td>${k === "time" || k === "line" ? esc(v) : `<a data-term="${esc((k === "level" ? "level=" : k + "=") + quote(String(v)))}">${esc(v)}</a>`}</td></tr>`).join("")}</table>
      <pre>${mark(r.raw, state.words)}</pre>
      <div class="acts"><a data-ctx>lines around it in ${esc(r.source)}</a><a data-only>only ${esc(r.source)}</a></div><div class="ctx" hidden></div>`;
    row.after(d);
    d.querySelectorAll("[data-term]").forEach((a) => a.addEventListener("click", (e) => { e.stopPropagation(); addTerm(a.dataset.term); }));
    d.querySelector("[data-only]").addEventListener("click", () => addTerm("source:" + quote(r.source)));
    d.querySelector("[data-ctx]").addEventListener("click", async () => {
      const ctx = d.querySelector(".ctx");
      try {
        const around = await api(`/api/context/${r.seq}?n=8`);
        ctx.innerHTML = around.map((x) => `<div class="${x.seq === r.seq ? "me" : ""}">${esc(stamp(x.time))}  ${esc(x.raw)}</div>`).join("");
      } catch (e) {
        ctx.textContent = e.message;
      }
      ctx.hidden = false;
    });
  }

  /* ---------- fields ---------- */
  async function fieldsPage() {
    const fields = await api("/api/fields?scan=50000&top=10&q=" + encodeURIComponent(effective()));
    PAGES.fields.after = () => {
      document.querySelectorAll(".card li[data-term]").forEach((li) => li.addEventListener("click", () => {
        state.page = "stream";
        addTerm(li.dataset.term);
      }));
      sizeBars();
    };
    const cards = fields.map((f) => {
      const top = f.top[0] ? f.top[0].count : 1;
      return `<article class="card"><h2><span>${esc(f.name)}</span><small>${num(f.count)}</small></h2>
        <p class="meta">${num(f.distinct)}${f.distinct >= 5000 ? "+" : ""} values${f.numeric ? " · numbers" : ""} · ${esc(f.sources.join(", "))}</p>
        <ul>${f.top.map((t) => `<li data-term="${esc(f.name + "=" + quote(t.value))}"><i data-w="${t.count / top}"></i><span class="v">${esc(t.value || "(empty)")}</span><span class="n">${num(t.count)}</span></li>`).join("")}</ul></article>`;
    }).join("");
    return `<div class="sheet"><h1>Fields</h1><p class="sub">${fields.length} fields in the newest 50 000 matching lines${qEl.value.trim() ? " for " + esc(qEl.value.trim()) : ""}</p><div class="cards">${cards}</div></div>`;
  }
  function sizeBars() {
    document.querySelectorAll("[data-w]").forEach((i) => { i.style.width = (parseFloat(i.dataset.w) * 100).toFixed(1) + "%"; });
  }

  /* ---------- sources ---------- */
  async function sourcesPage() {
    const srcs = await api("/api/sources");
    PAGES.sources.after = sizeBars;
    const rows = srcs.map((s) => {
      const total = Math.max(s.records, 1);
      const bar = ["fatal", "error", "warn", "info", "debug", "trace", ""].map((l) => (s.levels[l] ? `<i class="lb-${l || "none"}" data-w="${s.levels[l] / total}"></i>` : "")).join("");
      const formats = Object.entries(s.formats).sort((a, b) => b[1] - a[1]).map(([f, n]) => `${esc(f)}${Object.keys(s.formats).length > 1 ? " " + Math.round((100 * n) / total) + "%" : ""}`).join(", ");
      return `<tr><td><span class="swatch ${colour(s.name)}"></span> ${esc(s.name)}</td><td>${esc(formats)}</td><td class="n">${num(s.records)}</td><td class="n">${(s.bytes / 1048576).toFixed(1)} MB</td>
        <td><div class="levelbar">${bar}</div></td><td>${s.first ? esc(longStamp(s.first)) : "-"}</td><td>${s.last ? esc(longStamp(s.last)) : "-"}</td>
        <td>${s.error ? `<span class="err">${esc(s.error)}</span>` : s.follow ? "following" : "read once"}</td></tr>`;
    }).join("");
    const stats = await api("/api/meta");
    return `<div class="sheet"><h1>Sources</h1><p class="sub">${num(stats.stats.records)} lines kept of at most ${num(stats.stats.max)}${stats.stats.dropped ? `, ${num(stats.stats.dropped)} older ones let go` : ""}</p>
      <table class="grid"><thead><tr><th>Source</th><th>Format</th><th>Lines</th><th>Read</th><th>Levels</th><th>First</th><th>Last</th><th></th></tr></thead><tbody>${rows}</tbody></table>
      <p class="sub">${stats.mode === "demo" ? "Demo: five invented logs from a small shop. Forty minutes ago its database pool ran dry; try <code>status=504</code> or <code>PSQLException</code>." : ""}</p></div>`;
  }

  /* ---------- start ---------- */
  showRange();
  render();
})();
