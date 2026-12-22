# Pigeonhole brand assets

**Concept: many agents, one guarded door.** A cream cubby (the pigeonhole) with a single arched
door sits in the middle, with a small pigeon in the doorway. Four AI agents surround it: two robot
heads (coral with round eyes, amber with a visor), a blue chip with pins and a spark, and a mint
speech bubble with a spark. Each agent's line crosses the cubby and goes into the door: everything
an agent does passes through that one gate. This is variant B from `variants/`.

All artwork here is original. It does not use or imitate any third-party logo (no WhatsApp,
MCP, Claude, OpenAI, OpenCode or Antigravity marks). Keep it that way: do not add other
companies' logos to the icon, the README or release pages.

## Files

| File                     | Use                                                                  |
|--------------------------|----------------------------------------------------------------------|
| `icon.svg`               | App icon master. 1024×1024 canvas, 824×824 rounded-square body (radius 185) in the macOS Big Sur+ grid, with drop shadow. |
| `icon-1024.png`          | 1024 px render of `icon.svg`. Source for `pnpm tauri icon`.          |
| `icon-32.png`            | 32 px render, to check legibility at small sizes.                    |
| `icon-mark.svg`          | Mark without the background (cubby outlined), for the README and light/dark pages. |
| `variants/`              | Design history: variants A, B (adopted) and C with renders and `compare.png`. |
| `tray/connected.svg`     | Menu-bar glyph: cubby with a solid door and a pigeon cut out of it.  |
| `tray/connecting.svg`    | Menu-bar glyph: same, with a dashed cubby outline.                   |
| `tray/qr.svg`            | Menu-bar glyph: narrower cubby plus a small QR-style grid.            |
| `tray/disconnected.svg`  | Menu-bar glyph: cubby with a slash.                                  |

Tray glyphs are 18×18, pure black on transparent. Use them as macOS **template images** so the
system tints them for light and dark menu bars. Render them at 18 px and 36 px (@2x):

```sh
for s in connected connecting qr disconnected; do
  rsvg-convert -w 18 -h 18 tray/$s.svg -o $s.png
  rsvg-convert -w 36 -h 36 tray/$s.svg -o $s@2x.png
done
```

To regenerate the Tauri icon set from the master:

```sh
rsvg-convert -w 1024 -h 1024 assets/brand/icon.svg -o assets/brand/icon-1024.png
cd app && pnpm tauri icon ../assets/brand/icon-1024.png
```

## Palette

| Role                  | Hex       |
|-----------------------|-----------|
| Background top        | `#2E3F73` |
| Background bottom     | `#151C38` |
| Cubby (light)         | `#FBF6EC` |
| Cubby (shade)         | `#E6DCC8` |
| Cubby outline / door  | `#1E2A55` |
| Door deep             | `#0E1430` |
| Perch                 | `#C9BCA2` |
| Pigeon                | `#F4EDE1` |
| Small sparks          | `#FFFFFF` on dark, `#7F93CC` on light |
| Agent: robot (round eyes) | `#FF7A59` |
| Agent: speech bubble  | `#3DD6A3` |
| Agent: chip           | `#5AB8FF` |
| Agent: robot (visor), beak (accent) | `#FFC94A` |
| Agent faces / chip core | `#151C38` |

Connection lines use the colour of their agent.

## Usage notes

- Keep clear space around the mark of at least the width of one agent.
- Do not recolour single agents, rotate the mark or put it on busy photos.
- The name is written **Pigeonhole**: one word, capital P.
- Below 32 px, prefer the tray glyphs to the full icon.
