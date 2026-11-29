// term.js: the web UI's terminal, behind one small interface so the rest of
// the UI never touches the engine. Today the engine is xterm.js
// (vendor/xterm, see its README); another one goes in ENGINES below.
//
//   const t = ParkerTerm.create(el, { theme: ParkerTerm.themeFromPage() });
//   t.write(bytes)            output from the shell (string or Uint8Array)
//   t.onData(fn)              fn(string): keys and pastes, for the shell
//   t.onResize(fn)            fn(cols, rows) after fit() changes the size
//   t.fit()                   fit the grid to the element (call on layout changes)
//   t.size()                  {cols, rows}
//   t.focus() · t.selection() · t.setTheme(theme) · t.clear() · t.dispose()
"use strict";

(function () {
  const FONT = '"JetBrains Mono", ui-monospace, "SF Mono", Menlo, Consolas, monospace';

  const ENGINES = {
    xterm(el, o) {
      const X = window.Terminal;
      if (!X || !window.FitAddon) throw new Error("xterm.js isn't loaded");
      const term = new X({
        allowProposedApi: true, // the unicode11 addon needs it
        fontFamily: FONT,
        fontSize: o.fontSize || 12.5,
        cursorBlink: true,
        scrollback: o.scrollback || 5000,
        macOptionIsMeta: true, // Option+F/B move by word in the shell
        theme: o.theme || {},
      });
      const fit = new window.FitAddon.FitAddon();
      term.loadAddon(fit);
      if (window.Unicode11Addon) {
        // Emoji and CJK take two cells, as the shell expects.
        term.loadAddon(new window.Unicode11Addon.Unicode11Addon());
        term.unicode.activeVersion = "11";
      }
      if (window.WebLinksAddon) {
        term.loadAddon(new window.WebLinksAddon.WebLinksAddon((ev, uri) => {
          const w = window.open(uri, "_blank", "noopener,noreferrer");
          if (w) w.opener = null;
        }));
      }
      term.open(el);
      return {
        write: (d) => term.write(d),
        onData: (fn) => term.onData(fn),
        onResize: (fn) => term.onResize(({ cols, rows }) => fn(cols, rows)),
        fit: () => { try { fit.fit(); } catch (e) { /* hidden element: keep the old size */ } },
        size: () => ({ cols: term.cols, rows: term.rows }),
        focus: () => term.focus(),
        selection: () => term.getSelection(),
        setTheme: (t) => { term.options.theme = t; },
        clear: () => term.clear(),
        dispose: () => term.dispose(),
      };
    },
  };

  function create(el, opts) {
    const o = opts || {};
    const t = ENGINES[o.engine || "xterm"](el, o);
    t.fit();
    return t;
  }

  // themeFromPage builds a terminal theme from the UI's own colours, so the
  // terminal follows light and dark like the log viewer does.
  function themeFromPage() {
    const cs = getComputedStyle(document.documentElement);
    const v = (n, d) => (cs.getPropertyValue(n) || "").trim() || d;
    const bg = v("--code", "#0B1320");
    return {
      background: bg,
      foreground: v("--ink", "#F4F1EA"),
      cursor: v("--accent", "#FF8A3D"),
      cursorAccent: bg,
      selectionBackground: v("--accent-soft", "rgba(255,122,26,.25)"),
    };
  }

  window.ParkerTerm = { create, themeFromPage, engines: Object.keys(ENGINES) };
})();
