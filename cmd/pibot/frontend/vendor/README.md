# Vendored frontend files

Embedded with the app (`go:embed`), loaded only when needed. No npm, no build step (AGENTS.md §3).

| File | Version | Source | SHA-256 | License |
|---|---|---|---|---|
| `mermaid.min.js` | mermaid 12.2.0 (2026-10-13) | `dist/mermaid.min.js` from the npm tarball `mermaid-12.2.0.tgz` (registry integrity `sha512-w7nr/SFrLO7BaVTs3dQTvYSV6nYSBj0Yy9DjBhsIJtAcHqRzXSq4Pg32ujHZ/AdWsAMNEvvhbm5dt9E2tOiHzw==`) | `a8a6a6f805b074a8261a2825c86f99c8054acb3b35f50bb7e24a4f9f2c3c3b9f` | MIT |
| `ghostty-web.js`, `ghostty-web.LICENSE` | ghostty-web 0.4.0 (Coder, github.com/coder/ghostty-web) | `dist/ghostty-web.js` from `https://unpkg.com/ghostty-web@0.4.0/dist/ghostty-web.js`, the same file dimetron/pi-go vendors in `internal/webserver/static/vendor/` (checksums match). One ESM file with `ghostty-vt.wasm` inlined as a base64 data URL, so no `.wasm` is served. Used by `terminal.js` (spec 116). | `078b3fe37e4ef469d3f3d7772ee263070f8613e5a6f5ff305c85778907f45e72` | MIT |

To update: download the new tarball, check its integrity against `https://registry.npmjs.org/mermaid/<version>`,
copy `package/dist/mermaid.min.js` here, and update this table. Prefer a release at least two weeks old.
For ghostty-web, fetch `dist/ghostty-web.js` and the repository's `LICENSE` for the new version, then run
`go test ./cmd/pibot -run Ghostty`: it checks the bundle still exports `init`, `Terminal` and `FitAddon` and still
inlines its wasm.
