// Mascot avatars for agents on the managed ADK runtime (spec 102): a soft
// shape in one colour with two slanted eyes, drawn as inline SVG in a 64x64
// box. Go owns the names and the default (internal/mascot); this file only
// draws them. Unknown names fall back to a round teal mascot.

const NS = "http://www.w3.org/2000/svg";

// Rounded polygons are drawn as a filled polygon with a thick stroke of the
// same colour and round joins, which rounds every corner by half the stroke.
function poly(points, stroke) {
  return { tag: "polygon", attrs: { points, "stroke-width": stroke, "stroke-linejoin": "round" } };
}

function star(n, outer, inner, cx = 32, cy = 33, turn = -90) {
  const pts = [];
  for (let i = 0; i < n * 2; i++) {
    const r = i % 2 ? inner : outer;
    const a = ((turn + (i * 180) / n) * Math.PI) / 180;
    pts.push(`${(cx + r * Math.cos(a)).toFixed(1)},${(cy + r * Math.sin(a)).toFixed(1)}`);
  }
  return pts.join(" ");
}

// Each shape: body parts and where the eyes sit (centre between them).
const SHAPES = {
  round: { parts: [{ tag: "circle", attrs: { cx: 32, cy: 33, r: 25 } }], eyes: [32, 30] },
  pill: { parts: [{ tag: "rect", attrs: { x: 5, y: 17, width: 54, height: 34, rx: 17, transform: "rotate(-8 32 34)" } }], eyes: [33, 31] },
  squircle: { parts: [{ tag: "rect", attrs: { x: 11, y: 11, width: 42, height: 42, rx: 12, transform: "rotate(-12 32 32)" } }], eyes: [32, 30] },
  hex: { parts: [poly("32,10 52,21 52,43 32,54 12,43 12,21", 10)], eyes: [32, 31] },
  triangle: { parts: [poly("26,11 54,48 10,52", 12)], eyes: [30, 37] },
  shield: { parts: [poly("12,14 52,12 55,33 32,54 10,35", 10)], eyes: [32, 28] },
  flower: {
    parts: [
      ...[0, 60, 120, 180, 240, 300].map((d) => {
        const a = (d * Math.PI) / 180;
        return { tag: "circle", attrs: { cx: (32 + 15 * Math.cos(a)).toFixed(1), cy: (33 + 15 * Math.sin(a)).toFixed(1), r: 11 } };
      }),
      { tag: "circle", attrs: { cx: 32, cy: 33, r: 16 } },
    ],
    eyes: [32, 31],
  },
  star4: { parts: [poly(star(4, 29, 13, 32, 32, -90), 7)], eyes: [32, 30] },
  splat: { parts: [poly(star(7, 27, 17, 32, 33, -100), 7)], eyes: [32, 31] },
  gourd: {
    parts: [
      { tag: "circle", attrs: { cx: 32, cy: 37, r: 23 } },
      { tag: "path", attrs: { d: "M31 15 C30 10 27 7 23 6", fill: "none", "stroke-width": 4, "stroke-linecap": "round", class: "stem" } },
    ],
    eyes: [32, 35],
  },
};

function node(tag, attrs) {
  const n = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, String(v));
  return n;
}

// mascotSVG returns an <svg> for "<shape>/<colour>". The colour is a CSS
// class (.m-teal, ...) so light and dark mode can differ.
export function mascotSVG(value) {
  const [shapeName, colour] = String(value || "").split("/");
  const shape = SHAPES[shapeName] || SHAPES.round;
  const svg = node("svg", { viewBox: "0 0 64 64", class: `mascot-svg m-${colour || "teal"}`, "aria-hidden": "true" });
  for (const p of shape.parts) {
    const attrs = { ...p.attrs };
    if (p.attrs.class !== "stem") attrs.class = "body";
    svg.append(node(p.tag, attrs));
  }
  const [x, y] = shape.eyes;
  for (const dx of [-6, 6]) {
    svg.append(node("ellipse", { class: "eye", cx: x + dx, cy: y, rx: 3, ry: 6, transform: `rotate(-18 ${x + dx} ${y})` }));
  }
  return svg;
}
