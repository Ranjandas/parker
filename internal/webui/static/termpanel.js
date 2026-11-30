// termpanel.js: one terminal panel for the whole UI. Each shell is a tab;
// the panel docks at the bottom, floats over the page, hides to a bar, or
// pops out to its own window. Shells are the server's (term.go): they live
// on for a few minutes with no page, so a reload reattaches to them.
//
// app.js calls TP.init(info) once signed in, puts TP.topButton() in the top
// bar and TP.buttons(lab, node, small) where a node can open a shell, and
// TP.retheme() after a theme switch.
"use strict";

const TP = (() => {
  const KEY = "parker-term";
  const KEEP_MIN = 5; // the server's TermKeep, for the reattach note
  const I = {
    t: '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7"><path d="M3 4.5l3 3-3 3M8 11.5h5"/></svg>',
    copy: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="5" y="5" width="8.5" height="8.5" rx="1.5"/><path d="M3 10.5V3.8C3 3.3 3.3 3 3.8 3h6.7"/></svg>',
    lock: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="3" y="7" width="10" height="7" rx="1.5"/><path d="M5.5 7V5a2.5 2.5 0 0 1 5 0v2"/></svg>',
    float: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="2" y="3" width="12" height="10" rx="1.5"/><rect x="7.5" y="7.5" width="5" height="4" rx=".8" fill="currentColor" stroke="none"/></svg>',
    dock: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="2" y="3" width="12" height="10" rx="1.5"/><path d="M2 9.5h12"/><rect x="2.8" y="10" width="10.4" height="2.3" fill="currentColor" stroke="none"/></svg>',
    min: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7"><path d="M4 6l4 4 4-4"/></svg>',
    up: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7"><path d="M4 10l4-4 4 4"/></svg>',
    pop: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M9 3h4v4M13 3L7.5 8.5M11 9.5V13H3V5h3.5"/></svg>',
    x: '<svg width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M4 4l8 8M12 4l-8 8"/></svg>',
    search: '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="7" cy="7" r="4.5"/><path d="M10.5 10.5l3 3"/></svg>',
  };
  const h = (s) => String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const enc = new TextEncoder();

  const P = {
    on: false,       // this UI has a terminal
    alone: false,    // this window is the popped-out terminal
    mode: "dock",    // dock | float | min | out (in its own window) | closed
    h: 340,          // docked height
    fr: null,        // floating {x, y, w, h}
    tabs: [],        // see newTab
    active: "",      // key of the shown tab
    note: "",        // the reattach note
    el: null,
    win: null,       // the popped-out window, from this one
    bc: null,        // BroadcastChannel between this window and the popout
  };
  let seq = 0;

  // ---------- saved layout ----------
  function load() {
    try { return JSON.parse(localStorage.getItem(KEY) || "{}") || {}; } catch (e) { return {}; }
  }
  function save() {
    try {
      const o = load();
      Object.assign(o, { h: P.h, fr: P.fr, tabs: P.tabs.filter((t) => t.id).map((t) => ({ id: t.id, lab: t.lab, node: t.node, dc: t.dc })) });
      const a = P.tabs.find((t) => t.key === P.active);
      o.active = a && a.id ? a.id : "";
      if (!P.alone) o.mode = P.mode;
      localStorage.setItem(KEY, JSON.stringify(o));
    } catch (e) { /* private window: the layout just isn't kept */ }
  }

  // ---------- tabs and sockets ----------
  function newTab(lab, node, dc, id) {
    const host = document.createElement("div");
    host.className = "tterm";
    const t = { key: "t" + ++seq, id: id || "", lab, node, dc: dc || "", host, term: null, ws: null, state: "connecting", code: null, err: "", unseen: false, quiet: 0, bye: false };
    P.tabs.push(t);
    return t;
  }

  function ensureTerm(t) {
    if (t.term) return;
    body().appendChild(t.host);
    t.term = ParkerTerm.create(t.host, { theme: ParkerTerm.themeFromPage() });
    t.term.onData((d) => { if (t.ws && t.ws.readyState === 1) t.ws.send(enc.encode(d)); });
    t.term.onResize((cols, rows) => {
      if (t.ws && t.ws.readyState === 1) t.ws.send(JSON.stringify({ t: "size", cols, rows }));
      if (t.key === P.active) paintFoot();
    });
  }

  function connect(t, fresh) {
    ensureTerm(t);
    if (t.ws) { t.bye = true; try { t.ws.close(); } catch (e) { /* closed */ } }
    t.bye = false;
    t.state = "connecting"; t.err = ""; t.code = null;
    const q = new URLSearchParams();
    if (t.id && !fresh) q.set("id", t.id);
    else {
      t.id = "";
      const sz = t.term.size();
      q.set("lab", t.lab); q.set("node", t.node); q.set("cols", sz.cols); q.set("rows", sz.rows);
    }
    // A reattach replays the shell's recent output: start from a clean screen.
    t.term.reset();
    const ws = new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/ui/term?" + q);
    ws.binaryType = "arraybuffer";
    t.ws = ws;
    ws.onmessage = (ev) => {
      if (t.ws !== ws) return;
      if (typeof ev.data !== "string") {
        t.term.write(new Uint8Array(ev.data));
        // New output in a tab you aren't looking at (not the replay on attach).
        if ((t.key !== P.active || P.mode === "min" || P.mode === "out") && Date.now() > t.quiet) { if (!t.unseen) { t.unseen = true; paintTabs(); } }
        return;
      }
      let m = {};
      try { m = JSON.parse(ev.data); } catch (e) { return; }
      if (m.t === "hello") {
        t.id = m.id; t.state = m.ended ? "ended" : "live"; t.quiet = Date.now() + 500;
        const sz = t.term.size();
        ws.send(JSON.stringify({ t: "size", cols: sz.cols, rows: sz.rows }));
        save(); paint(); top();
      } else if (m.t === "exit") {
        t.state = "ended"; t.code = m.code; paint(); top();
      } else if (m.t === "error") {
        t.state = "error"; t.err = m.message || "the shell could not start"; paint();
      }
    };
    ws.onclose = (ev) => {
      if (t.ws !== ws) return;
      t.ws = null;
      if (t.bye || t.state === "ended" || t.state === "error") return;
      if (ev.reason === "opened in another page") { t.state = "elsewhere"; paint(); return; }
      if (ev.reason === "closed") { t.state = "ended"; paint(); return; }
      if (t.state === "connecting") { t.state = "error"; t.err = t.err || "could not reach the shell (signed out, or the UI stopped)"; paint(); return; }
      // The connection dropped (sleep, network): reattach once.
      t.state = "connecting"; paint();
      setTimeout(() => { if (P.tabs.includes(t) && !t.ws) connect(t); }, 1000);
    };
  }

  function dropSocket(t) {
    t.bye = true;
    if (t.ws) { try { t.ws.close(); } catch (e) { /* closed */ } }
    t.ws = null;
  }

  function endShell(t) {
    dropSocket(t);
    if (t.id) fetch("/ui/terms/" + encodeURIComponent(t.id), { method: "DELETE", credentials: "same-origin" }).catch(() => {});
  }

  function closeTab(t) {
    endShell(t);
    if (t.term) t.term.dispose();
    t.host.remove();
    const i = P.tabs.indexOf(t);
    P.tabs.splice(i, 1);
    if (P.active === t.key) {
      const n = P.tabs[Math.min(i, P.tabs.length - 1)];
      P.active = n ? n.key : "";
    }
    if (!P.tabs.length && !P.alone) P.mode = "closed";
    if (!P.tabs.length && P.alone) window.close();
    save(); paint(); top();
  }

  // open a shell on lab/node, or go to its tab. another: a second shell.
  function open(lab, node, another, dc) {
    if (!P.on) { offPop(); return; }
    if (P.mode === "out" && P.win && !P.win.closed) {
      const n = typeof nodeByName === "function" && S.status && S.status.lab === lab ? nodeByName(node) : null;
      P.bc.postMessage({ t: "open", lab, node, dc: n ? dcOf(n) : "", another });
      P.win.focus();
      return;
    }
    const have = P.tabs.find((t) => t.lab === lab && t.node === node && t.state !== "ended" && t.state !== "error");
    if (have && !another) { show(have.key); return; }
    const n = typeof nodeByName === "function" && S.status && S.status.lab === lab ? nodeByName(node) : null;
    const t = newTab(lab, node, n ? dcOf(n) : dc || "");
    if (P.mode === "closed" || P.mode === "min" || P.mode === "out") P.mode = P.alone ? "full" : load().lastShown || "dock";
    P.active = t.key;
    paint();
    // Size the grid to the panel before asking for the shell.
    requestAnimationFrame(() => { ensureTerm(t); fitActive(); connect(t, true); t.term.focus(); });
    top();
  }

  function show(key) {
    const t = P.tabs.find((x) => x.key === key);
    if (!t) return;
    P.active = key; t.unseen = false;
    if (P.mode === "min" || P.mode === "closed") P.mode = load().lastShown || "dock";
    if (t.state === "elsewhere") connect(t);
    paint(); save();
    requestAnimationFrame(() => { fitActive(); if (t.term) t.term.focus(); });
  }

  function fitActive() {
    const t = P.tabs.find((x) => x.key === P.active);
    if (t && t.term && P.mode !== "min" && P.mode !== "out" && P.mode !== "closed") t.term.fit();
  }

  // ---------- drawing ----------
  function body() { return P.el.querySelector(".tbody"); }

  function frame() {
    if (P.el) return;
    P.el = document.createElement("div");
    P.el.className = "tdk";
    P.el.innerHTML = `<div class="rz" title="Drag to resize"><i></i></div>
      <div class="tph"><span class="ttl">${I.t}Terminal</span><div class="ttabs" role="tablist"></div>
      <button class="tadd" data-tp="pick" title="Open a shell on another node" aria-label="Open a shell on another node">+</button>
      <span class="grow"></span><span class="tmin-n"></span><div class="tools"></div></div>
      <div class="tbody"><div class="tnote" hidden></div><div class="tover" hidden></div><div class="tempty" hidden></div></div>
      <div class="tfoot"></div>`;
    document.body.appendChild(P.el);
    new ResizeObserver(() => {
      fitActive();
      if (P.mode === "float") {
        const r = P.el.getBoundingClientRect();
        if (P.fr && (Math.round(r.width) !== P.fr.w || Math.round(r.height) !== P.fr.h)) { P.fr.w = Math.round(r.width); P.fr.h = Math.round(r.height); save(); }
      }
    }).observe(body());
    P.el.querySelector(".rz").addEventListener("pointerdown", dragDock);
    P.el.querySelector(".tph").addEventListener("pointerdown", dragFloat);
  }

  function paint() {
    if (!P.on) return;
    frame();
    const m = P.mode;
    const shown = m === "dock" || m === "float" || m === "full";
    P.el.className = "tdk " + m;
    P.el.hidden = m === "closed";
    document.documentElement.style.setProperty("--tdh", (m === "dock" ? P.h : m === "min" || m === "out" ? 42 : 0) + "px");
    document.body.classList.toggle("tdocked", !P.el.hidden && (m === "dock" || m === "min" || m === "out"));
    if (m === "float") {
      const f = P.fr || (P.fr = { w: Math.min(820, innerWidth - 40), h: Math.min(400, innerHeight - 80), x: 0, y: 0 });
      if (!f.x && !f.y) { f.x = Math.max(16, innerWidth - f.w - 32); f.y = Math.max(16, innerHeight - f.h - 32); }
      f.x = Math.min(Math.max(0, f.x), Math.max(0, innerWidth - 120));
      f.y = Math.min(Math.max(0, f.y), Math.max(0, innerHeight - 60));
      Object.assign(P.el.style, { left: f.x + "px", top: f.y + "px", width: f.w + "px", height: f.h + "px" });
    } else {
      Object.assign(P.el.style, { left: "", top: "", width: "", height: "" });
    }
    paintTabs();
    const tools = P.el.querySelector(".tools");
    const pop = P.alone ? "" : `<button class="ibtn" data-tp="pop" title="Open in its own window">${I.pop}</button>`;
    const x = `<button class="ibtn" data-tp="closeall" title="Close the panel and end every shell">${I.x}</button>`;
    tools.innerHTML = m === "full" ? x
      : m === "out" ? `<button class="btn sm" data-tp="back">Bring it back</button>`
      : m === "min" ? `<button class="ibtn" data-tp="unmin" title="Show the panel">${I.up}</button>${x}`
      : `${m === "float" ? `<button class="ibtn" data-tp="dock" title="Dock to the bottom">${I.dock}</button>` : `<button class="ibtn" data-tp="float" title="Float over the page">${I.float}</button>`}${pop}<button class="ibtn" data-tp="min" title="Hide the panel (shells keep running)">${I.min}</button>${x}`;
    const live = P.tabs.filter((t) => t.state !== "ended" && t.state !== "error").length;
    P.el.querySelector(".tmin-n").textContent = m === "out" ? "The terminal is in its own window" : m === "min" ? `${live} shell${live === 1 ? "" : "s"} running` : "";
    P.tabs.forEach((t) => { t.host.hidden = !(shown && t.key === P.active); });
    const t = P.tabs.find((x) => x.key === P.active);
    const ov = P.el.querySelector(".tover"), em = P.el.querySelector(".tempty"), note = P.el.querySelector(".tnote");
    em.hidden = !!t || !shown;
    em.innerHTML = `<b>No shells open.</b> Open one with <span class="k">+</span>, or with a node's <span class="k">${I.t}Terminal</span> button.`;
    note.hidden = !P.note || !shown;
    note.innerHTML = P.note ? `<i></i><span>${P.note}</span><button class="ibtn" data-tp="note" title="Dismiss">${I.x}</button>` : "";
    ov.hidden = true;
    if (t && shown) {
      t.host.classList.toggle("dim", t.state === "ended" || t.state === "error" || t.state === "elsewhere");
      if (t.state === "ended") over(ov, "bad", `<b>The shell on ${h(t.node)} exited${t.code != null && t.code >= 0 ? " (code " + t.code + ")" : ""}.</b> Its output stays until you close the tab; its history is kept for the next shell.`, `<button class="btn sm primary" data-tp="again">Start a new shell</button><button class="btn sm" data-tp="close">Close tab</button>`);
      else if (t.state === "error") over(ov, "bad", `<b>No shell on ${h(t.node)}.</b> ${h(t.err)}`, `<button class="btn sm primary" data-tp="again">Try again</button><button class="btn sm" data-tp="close">Close tab</button>`);
      else if (t.state === "elsewhere") over(ov, "idle", `<b>This shell is open in another window.</b>`, `<button class="btn sm primary" data-tp="here">Use it here</button>`);
    }
    paintFoot();
  }

  function paintFoot() {
    const shown = P.mode === "dock" || P.mode === "float" || P.mode === "full";
    const t = P.tabs.find((x) => x.key === P.active);
    const f = P.el.querySelector(".tfoot");
    if (t && shown) {
      const sz = t.term ? t.term.size() : { cols: 0, rows: 0 };
      const st = { live: '<span class="live">● live</span>', connecting: '<span class="muted">● connecting…</span>', ended: '<span class="bad">● exited</span>', error: '<span class="bad">● no shell</span>', elsewhere: '<span class="muted">● in another window</span>' }[t.state];
      f.innerHTML = `${st}<span class="mono">root · ${h(t.lab)}/${h(t.node)} · ${sz.cols}×${sz.rows}</span><span class="mono sp">${P.tabs.length} shell${P.tabs.length === 1 ? "" : "s"}</span>`;
    } else f.innerHTML = "";
  }

  function over(el, kind, text, btns) {
    el.hidden = false;
    el.innerHTML = `<i class="${kind}"></i><span>${text}</span><span class="sp"></span>${btns}`;
  }

  function paintTabs() {
    if (!P.el) return;
    P.el.querySelector(".ttabs").innerHTML = P.tabs.map((t) => {
      const ended = t.state === "ended" || t.state === "error";
      const label = t.dc || t.lab;
      return `<span class="ttab ${t.key === P.active ? "on" : ""} ${ended ? "ended" : ""}" role="tab" aria-selected="${t.key === P.active}" data-tp="tab" data-k="${t.key}" title="${h(t.lab + " / " + t.node)}">
        <span class="dot"></span>${h(t.node)}${label ? `<span class="dc">${h(label)}</span>` : ""}${t.unseen ? '<span class="act" title="New output"></span>' : ""}
        <button class="x" data-tp="x" data-k="${t.key}" title="Close the tab and end the shell" aria-label="Close ${h(t.node)}">${I.x}</button></span>`;
    }).join("");
  }

  // ---------- moving and resizing ----------
  function dragDock(e) {
    if (P.mode !== "dock") return;
    e.preventDefault();
    const y0 = e.clientY, h0 = P.h;
    const mv = (ev) => { P.h = Math.round(Math.min(Math.max(160, h0 + y0 - ev.clientY), innerHeight * 0.85)); document.documentElement.style.setProperty("--tdh", P.h + "px"); };
    const up = () => { removeEventListener("pointermove", mv); removeEventListener("pointerup", up); save(); fitActive(); };
    addEventListener("pointermove", mv);
    addEventListener("pointerup", up);
  }

  function dragFloat(e) {
    if (P.mode !== "float" || e.target.closest("button,.ttab")) return;
    e.preventDefault();
    const x0 = e.clientX - P.fr.x, y0 = e.clientY - P.fr.y;
    const mv = (ev) => {
      P.fr.x = Math.min(Math.max(0, ev.clientX - x0), innerWidth - 120);
      P.fr.y = Math.min(Math.max(0, ev.clientY - y0), innerHeight - 60);
      P.el.style.left = P.fr.x + "px"; P.el.style.top = P.fr.y + "px";
    };
    const up = () => { removeEventListener("pointermove", mv); removeEventListener("pointerup", up); save(); };
    addEventListener("pointermove", mv);
    addEventListener("pointerup", up);
  }

  function setMode(m) {
    P.mode = m;
    if (m === "dock" || m === "float") { try { const o = load(); o.lastShown = m; localStorage.setItem(KEY, JSON.stringify(o)); } catch (e) { /* ignore */ } }
    if (m === "dock" || m === "float") P.tabs.forEach((t) => { t.unseen = t.unseen && t.key !== P.active; });
    paint(); save(); top();
    requestAnimationFrame(() => { fitActive(); const t = P.tabs.find((x) => x.key === P.active); if (t && t.term && m !== "min") t.term.focus(); });
  }

  function toggle() {
    if (!P.on) { offPop(); return; }
    if (P.mode === "out") { if (P.win && !P.win.closed) P.win.focus(); return; }
    if (P.mode === "dock" || P.mode === "float") setMode("min");
    else setMode(load().lastShown || "dock");
  }

  // ---------- pop out ----------
  function popOut() {
    const w = window.open(location.pathname + "#/terminal", "parker-terminal", "popup,width=1000,height=640");
    if (!w) { toast("The browser blocked the window. Allow pop-ups for this page."); return; }
    P.win = w;
    // The popout reattaches to every shell; this window lets them go.
    P.tabs.forEach(dropSocket);
    P.mode = "out";
    P.pong = true;
    save();
    try { const o = load(); o.out = Date.now(); localStorage.setItem(KEY, JSON.stringify(o)); } catch (e) { /* ignore */ }
    paint(); top();
  }

  // The popout went away: take the shells back.
  function back(saved) {
    if (P.mode !== "out") return;
    adopt(saved);
    P.mode = P.tabs.length ? load().lastShown || "dock" : "closed";
    paint(); top();
  }

  // adopt makes this window's tabs match a saved list, reattaching each.
  function adopt(list) {
    const keep = new Set((list || []).map((x) => x.id));
    P.tabs.slice().forEach((t) => { if (t.id && !keep.has(t.id)) { dropSocket(t); if (t.term) t.term.dispose(); t.host.remove(); P.tabs.splice(P.tabs.indexOf(t), 1); } });
    (list || []).forEach((x) => {
      let t = P.tabs.find((y) => y.id === x.id);
      if (!t) t = newTab(x.lab, x.node, x.dc, x.id);
      connect(t);
    });
    if (!P.tabs.find((t) => t.key === P.active)) P.active = P.tabs.length ? P.tabs[P.tabs.length - 1].key : "";
  }

  // ---------- the node picker ----------
  async function pick(anchor) {
    closePick();
    let st = typeof S !== "undefined" ? S.status : null;
    if (!st) {
      // The popout has no lab page: list the nodes of the shown tab's lab.
      const a = P.tabs.find((x) => x.key === P.active) || P.tabs[0];
      if (a) { try { st = await call("Status", { lab: a.lab }); } catch (e) { st = null; } }
    }
    const nodes = st && st.nodes ? st.nodes.filter((n) => n.namespace) : [];
    const lab = st ? st.lab : "";
    const r = anchor.getBoundingClientRect();
    const d = document.createElement("div");
    d.className = "tpick";
    d.innerHTML = `<div class="q">${I.search}<input type="search" placeholder="${lab ? "Node in " + h(lab) : "Open a lab first"}" aria-label="Find a node" ${lab ? "" : "disabled"}></div><div class="rs"></div>
      <div class="ft"><kbd>↵</kbd> open a shell <kbd>⇧↵</kbd> another shell on an open node</div>`;
    document.body.appendChild(d);
    const w = 340;
    d.style.left = Math.max(8, Math.min(r.left, innerWidth - w - 8)) + "px";
    if (r.top > innerHeight / 2) d.style.bottom = innerHeight - r.top + 8 + "px"; else d.style.top = r.bottom + 8 + "px";
    let hl = 0;
    const inp = d.querySelector("input");
    const draw = () => {
      const q = inp.value.trim().toLowerCase();
      const list = nodes.filter((n) => !q || (n.name + " " + dcOf(n) + " " + (n.role || "")).toLowerCase().includes(q));
      hl = Math.min(hl, Math.max(0, list.length - 1));
      const groups = {};
      list.forEach((n) => { (groups[dcOf(n)] = groups[dcOf(n)] || []).push(n); });
      let i = 0;
      d.querySelector(".rs").innerHTML = Object.keys(groups).sort().map((dc) => `<h6>${h(dc)}</h6>` + groups[dc].map((n) => {
        const open = P.tabs.some((t) => t.lab === lab && t.node === n.name && t.state !== "ended" && t.state !== "error");
        const role = n.role === "leader" ? "leader" : n.role === "follower" ? "server" : (n.processes || []).map((p) => p.name).filter((p) => p !== "consul").slice(0, 2).join(", ");
        return `<div class="r ${i++ === hl ? "hl" : ""}" data-tp="pickone" data-node="${h(n.name)}"><b>${h(n.name)}</b><small>${h(role)}</small>${open ? '<span class="open">open · go to tab</span>' : ""}</div>`;
      }).join("")).join("") || `<div class="none">${lab ? "No node matches." : "Pick a lab on the left, then open a shell on one of its nodes."}</div>`;
      d._list = list;
    };
    inp.addEventListener("input", () => { hl = 0; draw(); });
    inp.addEventListener("keydown", (e) => {
      const list = d._list || [];
      if (e.key === "ArrowDown") { hl = Math.min(hl + 1, list.length - 1); draw(); e.preventDefault(); }
      else if (e.key === "ArrowUp") { hl = Math.max(hl - 1, 0); draw(); e.preventDefault(); }
      else if (e.key === "Enter" && list[hl]) { e.preventDefault(); closePick(); open(lab, list[hl].name, e.shiftKey); }
      else if (e.key === "Escape") { closePick(); }
    });
    d._lab = lab;
    draw();
    inp.focus();
    P.el.querySelector(".tadd").classList.add("on");
  }
  function closePick() {
    document.querySelectorAll(".tpick").forEach((x) => x.remove());
    if (P.el) P.el.querySelector(".tadd").classList.remove("on");
  }

  // ---------- off ----------
  function offPop(anchor) {
    closeOff();
    const b = anchor || document.querySelector(".ttog");
    if (!b) return;
    const r = b.getBoundingClientRect();
    const d = document.createElement("div");
    d.className = "tpop";
    d.innerHTML = `<h5>${I.lock} The terminal is off on this UI</h5>
      <p>This is the daemon's own UI (<em>--listen</em>), which other machines can reach. The terminal opens root shells in the lab's nodes, so here it's off unless the daemon allows it:</p>
      <pre>$ parker daemon --listen :7443 <b>--terminal</b></pre>
      <p>It's on in <em>parker ui</em>, which serves the UI on your own machine.</p>
      <small>Copy command still copies the <em>parker exec</em> line for your own terminal.</small>`;
    document.body.appendChild(d);
    d.style.left = Math.max(8, Math.min(r.left, innerWidth - 388)) + "px";
    d.style.top = r.bottom + 10 + "px";
  }
  function closeOff() { document.querySelectorAll(".tpop").forEach((x) => x.remove()); }

  // ---------- buttons elsewhere in the UI ----------
  function topButton() {
    if (!P.on) return `<button class="btn sm ttog term-off" data-tp="off" title="The terminal is off on this UI">${I.lock}Terminal</button>`;
    const n = P.tabs.length;
    const shown = P.mode === "dock" || P.mode === "float";
    return `<button class="btn sm ttog ${shown ? "term-open" : ""}" data-tp="toggle" title="Show or hide the terminal (Ctrl+\`)" aria-label="Terminal">${I.t}<span class="tl">Terminal</span>${n ? `<span class="n">${n}</span>` : ""}<kbd>Ctrl \`</kbd></button>`;
  }
  function top() {
    const b = document.querySelector(".ttog");
    if (b) b.outerHTML = topButton();
    document.querySelectorAll('[data-tp="open"]').forEach((x) => {
      x.classList.toggle("term-open", P.tabs.some((t) => t.lab === x.dataset.lab && t.node === x.dataset.node && t.state !== "ended" && t.state !== "error"));
    });
  }

  function buttons(lab, node, small) {
    const copy = `<button class="btn sm" data-act="shell" data-sel="${h(node)}" title="Copy: parker exec ${h(lab)} ${h(node)}">${I.copy}${small ? "" : "Copy command"}</button>`;
    if (!P.on) return `<span class="shgrp"><button class="btn sm term-off" data-tp="off" title="The terminal is off on this UI">${I.lock}Terminal</button>${copy}</span>`;
    const open = P.tabs.some((t) => t.lab === lab && t.node === node && t.state !== "ended" && t.state !== "error");
    return `<span class="shgrp"><button class="btn sm ${open ? "term-open" : ""}" data-tp="open" data-lab="${h(lab)}" data-node="${h(node)}" title="${open ? "Go to its tab in the terminal (Shift: another shell)" : "Open a shell on " + h(node) + " in the terminal"}">${I.t}Terminal</button>${copy}</span>`;
  }

  function retheme() {
    const th = ParkerTerm.themeFromPage();
    P.tabs.forEach((t) => { if (t.term) t.term.setTheme(th); });
  }

  // ---------- events ----------
  function onClick(e) {
    if (!e.target.closest(".tpick") && !e.target.closest('[data-tp="pick"]')) closePick();
    if (!e.target.closest(".tpop") && !e.target.closest('[data-tp="off"]')) closeOff();
    const b = e.target.closest("[data-tp]");
    if (!b) return;
    const k = b.dataset.tp;
    const t = P.tabs.find((x) => x.key === (b.dataset.k || P.active));
    e.preventDefault();
    switch (k) {
      case "toggle": toggle(); break;
      case "off": offPop(b); break;
      case "open": open(b.dataset.lab, b.dataset.node, e.shiftKey); break;
      case "tab": show(b.dataset.k); break;
      case "x": e.stopPropagation(); if (t) closeTab(t); break;
      case "pick": if (document.querySelector(".tpick")) closePick(); else pick(b); break;
      case "pickone": { const lab = b.closest(".tpick")._lab; closePick(); open(lab, b.dataset.node, e.shiftKey); break; }
      case "dock": setMode("dock"); break;
      case "float": setMode("float"); break;
      case "min": setMode("min"); break;
      case "unmin": setMode(load().lastShown || "dock"); break;
      case "pop": popOut(); break;
      case "back": if (P.win && !P.win.closed) P.win.close(); back(load().tabs); break;
      case "note": P.note = ""; paint(); break;
      case "again": if (t) { connect(t, true); requestAnimationFrame(() => t.term.focus()); } break;
      case "here": if (t) connect(t); break;
      case "close": if (t) closeTab(t); break;
      case "closeall": closeAll(); break;
    }
  }

  async function closeAll() {
    const live = P.tabs.filter((t) => t.state === "live" || t.state === "connecting").length;
    if (live && typeof confirmDialog === "function") {
      const r = await confirmDialog({ title: `End ${live} shell${live === 1 ? "" : "s"}?`, body: "Closing the terminal ends every shell in it. To keep them running, hide the panel instead.", ok: "End shells" });
      if (!r.ok) return;
    }
    P.tabs.slice().forEach(closeTab);
    if (P.alone) { window.close(); return; }
    // With no tabs there was nothing for closeTab to hide: close the panel.
    P.mode = "closed";
    save(); paint(); top();
  }

  function onKey(e) {
    if (e.ctrlKey && !e.altKey && !e.metaKey && (e.code === "Backquote" || e.key === "`")) {
      e.preventDefault(); e.stopPropagation();
      toggle();
    }
  }

  // ---------- start ----------
  async function init(info, alone) {
    P.on = !!info.terminal;
    P.alone = !!alone;
    addEventListener("click", onClick, true);
    addEventListener("keydown", onKey, true);
    if (!P.on) return;
    try { matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => setTimeout(retheme)); } catch (e) { /* old browser */ }
    const o = load();
    P.h = Math.min(Math.max(160, o.h || 340), Math.round(innerHeight * 0.85));
    P.fr = o.fr || null;
    if ("BroadcastChannel" in window) {
      P.bc = new BroadcastChannel(KEY);
      P.bc.onmessage = (ev) => {
        const m = ev.data || {};
        if (P.alone && m.t === "open") open(m.lab, m.node, m.another, m.dc);
        if (P.alone && m.t === "ping") P.bc.postMessage({ t: "pong" });
        if (!P.alone && m.t === "back") back(m.tabs);
        if (!P.alone && m.t === "pong") P.pong = true;
      };
    }
    if (P.alone) {
      P.mode = "full";
      document.body.classList.add("tdk-alone");
      addEventListener("pagehide", () => { save(); if (P.bc) P.bc.postMessage({ t: "back", tabs: load().tabs }); });
    } else {
      P.mode = o.mode === "min" ? "min" : o.mode === "closed" ? "closed" : o.lastShown || "dock";
    }
    // Reattach to this browser's shells that the server still has.
    let have = [];
    try {
      const r = await fetch("/ui/terms", { credentials: "same-origin" });
      if (r.ok) have = (await r.json()).shells || [];
    } catch (e) { /* none */ }
    const ids = new Set(have.map((s) => s.id));
    const mine = (o.tabs || []).filter((x) => ids.has(x.id));
    if (!P.alone && o.mode === "out" && P.bc) {
      // The popout of an earlier page may still be open: leave it the shells.
      P.bc.postMessage({ t: "ping" });
      await new Promise((r) => setTimeout(r, 300));
      if (P.pong) { P.mode = "out"; paint(); top(); return; }
      P.mode = o.lastShown || "dock";
    }
    if (!mine.length && !P.alone) P.mode = "closed";
    paint();
    if (mine.length) {
      adopt(mine);
      const a = P.tabs.find((t) => t.id === o.active);
      if (a) P.active = a.key;
      if (!P.alone) P.note = `Reattached to ${mine.length === 1 ? "<b>" + h(mine[0].node) + "</b>" : mine.length + " shells"} after the page reloaded. Shells live on for ${KEEP_MIN} min with no page open.`;
      paint();
      requestAnimationFrame(fitActive);
      if (P.note) setTimeout(() => { P.note = ""; paint(); }, 8000);
    }
    save();
    top();
  }

  return { init, topButton, buttons, retheme, open, _state: P };
})();
