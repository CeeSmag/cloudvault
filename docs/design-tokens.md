# Design tokens

The web UI's colours come from one palette, `frontend/src/assets/palette.css`.
The `@theme` block in `frontend/src/assets/main.css` (Tailwind 4) maps palette values onto the Tailwind colour
scales the components use, so every component follows the palette without
per-component overrides. A few shades are blends
between two palette colours where the palette has no value of its own.

## Roles

| Role | Tailwind scale | Key values |
|---|---|---|
| Surfaces (dark theme) | `vault` | page `950` #141413, card `900` #1f1e1c, row hover `850` #282826, border `800` #30302e |
| Text | `slate` | primary `100` #F4F3EE (brand White Smoke), secondary `300` #d2d1c7, muted `400` #B1ADA1 (brand Dark Gray), tertiary `500` #a29f95 |
| Accent | `primary` (and `indigo`) | brand Indian Red #D97757 = `400`; buttons `600` #ae461c, hover `500` #c25124 |
| Danger | `rose` / `red` | text `400` #ec7e7e, buttons `600` #b93535 |
| Success | `emerald` / `green` | text `400` #61c454, buttons `600` #107c41 |
| Warning | `amber` / `yellow` | text `400` #f5be4f |
| Info / streams | `sky` / `blue` | text `400` #61aeee, buttons `600` #256bc1 |
| Video optimisation | `purple` / `violet` | text `400` #c678dd, buttons `600` #8250df |

## Contrast (WCAG 2.1 AA)

Text on surfaces (`vault-950 / 900 / 850 / 800`):

| Text | 950 | 900 | 850 | 800 |
|---|---|---|---|---|
| slate-100 | 16.6 | 15.0 | 13.3 | 11.9 |
| slate-300 | 12.0 | 10.9 | 9.6 | 8.6 |
| slate-400 | 8.2 | 7.4 | 6.6 | 5.9 |
| slate-500 | 7.0 | 6.3 | 5.6 | 5.0 |
| primary-400 | 5.9 | 5.3 | 4.7 | 4.2* |
| rose-400 | 6.9 | 6.2 | 5.5 | 4.9 |
| emerald-400 | 8.4 | 7.6 | 6.7 | 6.0 |
| amber-400 | 10.9 | 9.8 | 8.7 | 7.8 |
| sky-400 | 7.7 | 7.0 | 6.2 | 5.5 |
| purple-400 | 6.3 | 5.7 | 5.0 | 4.5 |

White text on filled buttons: primary-600 5.7, primary-500 4.7, rose-600 5.8,
rose-500 4.8, emerald-600 5.3, sky-600 5.3, purple-600 5.1.

\* `vault-800` is used for borders and hover backgrounds; accent text is not
placed on it (verified with axe-core). The brand Indian Red is **not** used as
a background behind white text (3.1:1 - fails AA), which is why filled buttons
use the deeper terracottas.

## Other tokens
- Focus: 2px `--brand-indian-red` outline on `:focus-visible` (keyboard only).
- Motion: all animations and transitions collapse under `prefers-reduced-motion`.
