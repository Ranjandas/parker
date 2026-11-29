# xterm.js, vendored

The web UI's terminal draws with [xterm.js](https://github.com/xtermjs/xterm.js)
(MIT, see `LICENSE`). The UI has no build step, so these are the packages'
browser builds, copied as they are with the `sourceMappingURL` line removed.
`static/term.js` is the only file that uses them.

| File | Package | Version | SHA-256 |
|---|---|---|---|
| `xterm.js` | `@xterm/xterm` (`lib/xterm.js`) | 6.0.0 | `98d0973151aff2991d335b1adbbdac2e14da26341abe329d677d4c0034402bdf` |
| `xterm.css` | `@xterm/xterm` (`css/xterm.css`) | 6.0.0 | `854a7c0fb70e8b1a083c16797ab827299fb18744f5ad34f227b48337e33293c6` |
| `addon-fit.js` | `@xterm/addon-fit` | 0.11.0 | `4df3789fa7bff5d545ba38462a8cd2f7460ba971021bce3f81c2870f937a201e` |
| `addon-unicode11.js` | `@xterm/addon-unicode11` | 0.9.0 | `19b5afa48aa21fb59a0337194f2c66e09d8b19f929be91cb3d2ededc4374f4f4` |
| `addon-web-links.js` | `@xterm/addon-web-links` | 0.12.0 | `e34337f790d1cc817312a1ac1c00c473a7c504f471a70086db57ca9cd0335ca9` |

`TestVendoredXterm` checks the files match this table, so an update changes
both. To update:

```console
$ npm pack @xterm/xterm @xterm/addon-fit @xterm/addon-unicode11 @xterm/addon-web-links
$ # copy lib/*.js (without the sourceMappingURL line) and css/xterm.css here,
$ # then update the versions and sums above (sha256sum *.js *.css)
```

Why xterm.js and not ghostty-web: see issue #223.
