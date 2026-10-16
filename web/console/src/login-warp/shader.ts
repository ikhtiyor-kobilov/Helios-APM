/*
 * The warp tunnel, as one fragment shader over a full-screen triangle.
 *
 * Everything is a function of where the pixel is in the tunnel: its distance
 * from the vanishing point gives a depth (z = K / r — the closer to the
 * centre, the further away), and its angle gives a position around the wall.
 * Travel is a single number the CPU integrates from the mood's speed, so a
 * change of speed never makes the picture jump.
 *
 * The angle comes from atan(), which has a seam at ±π. Nothing here samples
 * a non-periodic function of the angle: every use is either an integer
 * frequency (sin(3a) meets itself across the seam) or a cell index, where the
 * seam only means two neighbouring cells are different cells — which they
 * already were. Anti-aliasing widths are computed from r analytically rather
 * than with fwidth(), because fwidth() of the angle sees the seam as a jump
 * of 2π and would draw a line along it.
 */

export const WARP_VERTEX = /* glsl */ `#version 300 es
in vec2 position;
void main() {
  gl_Position = vec4(position, 0.0, 1.0);
}
`

/** Keystroke rings alive at once. A ring lives 1.1 s, so eight cover a
 *  fast typist's burst without the oldest vanishing mid-flight. */
export const PULSE_SLOTS = 8

export const WARP_FRAGMENT = /* glsl */ `#version 300 es
precision highp float;

uniform vec2 uRes;
uniform float uTime;
uniform float uTravel;
uniform float uSpin;
uniform float uGlow;
uniform float uOpen;
uniform float uError;
uniform float uStretch;
uniform float uFlash;
uniform float uFade;
uniform vec2 uPointer;
uniform vec2 uPulse[${PULSE_SLOTS}];

uniform vec3 cVoid;
uniform vec3 cDeep;
uniform vec3 cCyan;
uniform vec3 cViolet;
uniform vec3 cMagenta;
uniform vec3 cGold;
uniform vec3 cCore;
uniform vec3 cError;

out vec4 fragColor;

const float TAU = 6.28318530718;
// Depth per unit of 1/r. Larger pushes everything further down the tunnel.
const float K = 0.32;

float hash11(float n) { return fract(sin(n * 127.1) * 43758.5453); }
float hash21(vec2 p) { return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453); }

// One of the four lights, picked by a hash: cyan and violet most of the
// time, magenta less, gold rarely — so the brand's colour is an accent in
// the picture, not its ground.
vec3 lightFor(float h) {
  if (h < 0.38) return cCyan;
  if (h < 0.74) return cViolet;
  if (h < 0.93) return cMagenta;
  return cGold;
}

void main() {
  float px = 1.0 / uRes.y;
  vec2 p = (gl_FragCoord.xy - 0.5 * uRes) * px;

  // The far end leans towards the pointer and the near walls do not, so the
  // tunnel bends rather than the whole picture sliding.
  vec2 q = p - uPointer / (1.0 + 5.0 * length(p));
  float r = max(length(q), 1e-3);
  float a = atan(q.y, q.x);

  float z = K / r;
  float zt = z + uTravel;
  // Screen distance per unit of depth, at this pixel: d(r)/dz = r*r / K.
  float dzScreen = r * r / K;

  // The walls turn slowly, and twist a little more the further they are.
  float aw = a + uSpin + 0.18 * sin(z * 0.55 + uTravel * 0.21);

  // How much of the tunnel's structure is visible: none in the far haze,
  // where the core's light takes over, and all of it near the edges.
  float haze = smoothstep(0.015, 0.22, r);

  vec3 col = cDeep * (0.5 + 0.5 * smoothstep(0.0, 1.4, r));

  // --- panels ---------------------------------------------------------------
  // The wall is tiled: 18 panels round, one every 0.7 units deep.
  float segs = 18.0;
  float fa = aw / TAU * segs;
  float fz = zt / 0.7;
  float aaA = px / r * segs / TAU * 1.5;
  float aaZ = px / dzScreen / 0.7 * 1.5;
  float lineA = 1.0 - smoothstep(0.0, aaA + 0.012, 0.5 - abs(fract(fa) - 0.5));
  float lineZ = 1.0 - smoothstep(0.0, aaZ + 0.02, 0.5 - abs(fract(fz) - 0.5));
  float grid = max(lineA, lineZ);
  vec3 gridCol = mix(cViolet, cCyan, 0.5 + 0.5 * sin(fz * 0.37 + uTime * 0.2));
  // Faint, and fainter with depth: the grid is texture, not a subject.
  col += gridCol * grid * 0.09 * haze * smoothstep(0.05, 0.6, r);

  // A few panels are lit, each on its own slow blink: the tunnel is a
  // machine, and its lights are on.
  vec2 cell = vec2(floor(fa), floor(fz));
  float hc = hash21(cell);
  float lit = step(0.9, hc) * (0.55 + 0.45 * sin(uTime * (1.0 + 2.0 * hc) + hc * 40.0));
  vec2 inCell = abs(vec2(fract(fa), fract(fz)) - 0.5);
  // Lit as a glowing frame round the panel, not a filled block.
  float edge = max(inCell.x, inCell.y);
  float panelMask = smoothstep(0.32, 0.44, edge) * (1.0 - smoothstep(0.44, 0.5, edge));
  // Mid-depth only: near the screen's edge one panel spans hundreds of
  // pixels, and a lit one there reads as a stray bar, not a light.
  float midDepth = 1.0 - smoothstep(0.22, 0.4, r);
  col += lightFor(hash11(hc * 91.0)) * lit * panelMask * 0.5 * haze * midDepth;

  // --- rings ----------------------------------------------------------------
  // A ring of light every 1.6 units deep, broken into arcs that turn.
  float ringStep = 1.6;
  float rp = zt / ringStep;
  float idx = floor(rp + 0.5);
  float dz = abs(rp - idx) * ringStep;
  float w = 0.002 + 0.006 * r;
  float d = dz * dzScreen;
  float ring = exp(-(d * d) / (w * w));
  float arcs = smoothstep(-0.35, 0.55, sin(aw * 3.0 + idx * 1.7 + uTime * (0.4 + hash11(idx) * 0.6)));
  float halo = exp(-d / (w * 6.0)) * 0.3;
  // Only some rings are lit at all, so the tunnel has rhythm, not stripes.
  float ringOn = 0.25 + 0.75 * step(0.35, hash11(idx * 7.3));
  col += lightFor(hash11(idx)) * (ring * (0.2 + 0.8 * arcs) * 2.4 + halo * arcs) * ringOn * haze;

  // --- rails ----------------------------------------------------------------
  // Four lines of light running the length of the wall, with packets of
  // brighter light travelling along them. Integer angular frequency, so the
  // rails meet themselves across atan's seam.
  float railA = aw * 2.0 + 0.6;
  float railW = px / r * 2.0 * 1.2;
  float railD = abs(sin(railA)) / max(railW * 2.0, 1e-4);
  float rail = exp(-railD * railD);
  float packets = pow(0.5 + 0.5 * sin(zt * 2.2 - uTime * 0.6 + floor(railA / 3.14159) * 2.0), 6.0);
  vec3 railCol = mix(cMagenta, cCyan, step(0.0, sin(railA * 0.5 + 0.8)));
  col += railCol * rail * (0.25 + 1.4 * packets) * haze * smoothstep(0.04, 0.35, r);

  // --- streaks --------------------------------------------------------------
  // Stars rushing past: one per narrow wedge, each at its own speed. On the
  // jump they stretch into the long lines of a ship going to warp.
  float wedges = 180.0;
  float fw = a / TAU * wedges;
  float wid = floor(fw);
  float hw = hash11(wid + 13.0);
  float across = fract(fw) - 0.5;
  float angW = exp(-(across * across) / 0.012);
  float len = 0.018 + 0.05 * hw + uStretch * 0.55;
  float sp = fract(hw * 17.0 + (z * 0.06 + uTravel * (0.035 + 0.03 * hw)));
  float dash = smoothstep(0.0, len, sp) * (1.0 - smoothstep(len, len + 0.01, sp));
  dash *= step(0.35, hw);
  vec3 starCol = mix(lightFor(hash11(wid * 3.1)), cCore, 0.3);
  col += starCol * dash * angW * (0.9 + uStretch * 1.8) * smoothstep(0.03, 0.3, r);

  // --- keystrokes -----------------------------------------------------------
  for (int i = 0; i < ${PULSE_SLOTS}; i++) {
    vec2 pulse = uPulse[i];
    if (pulse.y <= 0.0) continue;
    float pw = 0.005 + 0.016 * pulse.x;
    float pd = (r - pulse.x) / pw;
    // Cyan, not white: seen through the form's glass a white ring blurs into
    // a grey smudge, a coloured one into a glow.
    col += mix(cCyan, cCore, 0.25) * exp(-pd * pd) * pulse.y * 0.75;
  }

  col *= uGlow;

  // --- the far end ----------------------------------------------------------
  // Tight, so the far end is a point of light and not a fog over the page.
  float core = exp(-r * 14.0) * 0.9 + exp(-r * 45.0) * 1.2;
  col += mix(cViolet, cCore, 0.5) * core * (0.85 + 0.15 * sin(uTime * 1.3));
  col += cCyan * exp(-r * 5.0) * 0.08;
  // The jump's flash: a white bloom from the far end, concentrated so the
  // screen goes to light at the centre, not to grey everywhere.
  col += cCore * uFlash * (exp(-r * 4.0) * 2.4 + exp(-r * 1.4) * 0.3);

  // A refusal reddens the light, keeping its shape.
  float lum = dot(col, vec3(0.299, 0.587, 0.114));
  col = mix(col, cError * lum * 1.5, uError * 0.6);

  // Soft tone curve: bright things saturate into colour instead of clipping.
  col = vec3(1.0) - exp(-col * 1.15);

  // Darker towards the corners, so the form's side of the page stays calm.
  float vig = 1.0 - smoothstep(0.3, 1.35, length(p * vec2(0.85, 1.0)));
  col *= mix(0.55, 1.0, vig);

  col = mix(cVoid, col, uOpen);
  col = mix(col, cVoid, uFade);
  fragColor = vec4(col, 1.0);
}
`
