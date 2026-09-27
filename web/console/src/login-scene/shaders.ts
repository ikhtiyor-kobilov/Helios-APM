/*
 * GLSL for the login sun.
 *
 * Written against RawShaderMaterial, so three.js injects nothing: no colour-
 * space conversion, no tone mapping chunk. The token colours are sRGB values
 * meant to be shown as they are, the same as they are in CSS, and a
 * conversion here would make the sun a different gold from the button beside
 * it.
 *
 * One pass, one triangle. Bloom, grain and the lens fringe are all computed
 * analytically in the same shader rather than by a post-processing chain:
 * the picture is a function of distance from one circle, so every glow can
 * be written as a falloff instead of blurred out of a render target — which
 * is what keeps this cheap enough for a laptop's integrated GPU at 60 fps.
 *
 * Every length is in units of the sun's radius, so the picture scales with
 * the window, and zooming the radius during the success dive zooms the
 * granulation with it.
 */

const NOISE = /* glsl */ `
// Hashes without sin(): sin-based hashes band visibly on some mobile GPUs at
// the magnitudes a 3-D lattice reaches.
float hash12(vec2 p) {
  vec3 p3 = fract(vec3(p.xyx) * 0.1031);
  p3 += dot(p3, p3.yzx + 33.33);
  return fract((p3.x + p3.y) * p3.z);
}

float hash13(vec3 p3) {
  p3 = fract(p3 * 0.1031);
  p3 += dot(p3, p3.zyx + 31.32);
  return fract((p3.x + p3.y) * p3.z);
}

vec3 hash33(vec3 p3) {
  p3 = fract(p3 * vec3(0.1031, 0.1030, 0.0973));
  p3 += dot(p3, p3.yxz + 33.33);
  return fract((p3.xxy + p3.yxx) * p3.zyx);
}

float noise2(vec2 p) {
  vec2 i = floor(p);
  vec2 f = fract(p);
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash12(i), hash12(i + vec2(1.0, 0.0)), u.x),
             mix(hash12(i + vec2(0.0, 1.0)), hash12(i + vec2(1.0, 1.0)), u.x), u.y);
}

float noise3(vec3 p) {
  vec3 i = floor(p);
  vec3 f = fract(p);
  vec3 u = f * f * (3.0 - 2.0 * f);
  return mix(
    mix(mix(hash13(i), hash13(i + vec3(1.0, 0.0, 0.0)), u.x),
        mix(hash13(i + vec3(0.0, 1.0, 0.0)), hash13(i + vec3(1.0, 1.0, 0.0)), u.x), u.y),
    mix(mix(hash13(i + vec3(0.0, 0.0, 1.0)), hash13(i + vec3(1.0, 0.0, 1.0)), u.x),
        mix(hash13(i + vec3(0.0, 1.0, 1.0)), hash13(i + vec3(1.0, 1.0, 1.0)), u.x), u.y),
    u.z);
}

float fbm3(vec3 p) {
  float v = 0.0;
  float a = 0.5;
  for (int i = 0; i < 3; i++) {
    v += a * noise3(p);
    p = p * 2.07 + vec3(17.1, 9.2, 4.3);
    a *= 0.5;
  }
  return v;
}

// Cellular noise with moving feature points: the granulation. Returns the
// distances to the nearest and second-nearest points; where they are nearly
// equal is a lane between two cells, where they differ most is a cell's hot
// rising centre.
vec2 worley3(vec3 p, float t) {
  vec3 i = floor(p);
  vec3 f = fract(p);
  float f1 = 8.0;
  float f2 = 8.0;
  for (int z = -1; z <= 1; z++)
  for (int y = -1; y <= 1; y++)
  for (int x = -1; x <= 1; x++) {
    vec3 g = vec3(float(x), float(y), float(z));
    vec3 o = hash33(i + g);
    o = 0.5 + 0.42 * sin(t + 6.2831 * o);
    vec3 r = g + o - f;
    float d = dot(r, r);
    if (d < f1) { f2 = f1; f1 = d; }
    else if (d < f2) { f2 = d; }
  }
  return sqrt(vec2(f1, f2));
}
`

/** One oversized triangle covering the viewport: no quad seam down the
 *  diagonal, and three vertices instead of six. */
export const SUN_VERTEX = /* glsl */ `
precision highp float;
attribute vec3 position;
void main() {
  gl_Position = vec4(position.xy, 0.0, 1.0);
}
`

export const SUN_FRAGMENT = /* glsl */ `
precision highp float;

uniform vec2 u_res;
uniform float u_dpr;
uniform vec3 u_sun;        // centre (device px, GL origin) and radius (device px)
uniform vec2 u_starShift;  // the stars' own parallax, smaller than the sun's
uniform float u_time;
uniform float u_boil;      // convection time: integrated, so a speed change never jumps
uniform float u_heat;
uniform float u_reach;
uniform float u_activity;
uniform float u_error;
uniform float u_rise;
uniform float u_dark;
uniform vec4 u_loops[3];   // (angle, half width, height, glow)
uniform vec4 u_flares[4];  // (angle, lift, glow, seed)

uniform vec3 c_void;
uniform vec3 c_sky;
uniform vec3 c_core;
uniform vec3 c_inner;
uniform vec3 c_surface;
uniform vec3 c_deep;
uniform vec3 c_limb;
uniform vec3 c_star;
uniform vec3 c_error;

${NOISE}

const float PI = 3.14159265;

// Brightness to colour along the palette, coolest to hottest. Values past 1
// run on into the near-white of the core, which is where granule centres sit.
vec3 ramp(float b) {
  b = clamp(b, 0.0, 1.4);
  vec3 c = mix(c_deep * 0.35, c_deep, smoothstep(0.0, 0.35, b));
  c = mix(c, c_surface, smoothstep(0.3, 0.7, b));
  c = mix(c, c_inner, smoothstep(0.65, 1.0, b));
  c = mix(c, c_core, smoothstep(0.95, 1.4, b));
  return c;
}

// Signed angle from a to b, wrapped to -π..π.
float angleTo(float a, float b) {
  return mod(b - a + PI, 2.0 * PI) - PI;
}

vec3 surface(vec2 d, float rho) {
  float z = sqrt(max(0.0, 1.0 - rho * rho));
  vec3 n = vec3(d, z);

  // The sphere turns, slowly: a sixth of a degree a second, so a minute on
  // the page moves the surface under the limb by about one granule.
  float spin = u_time * 0.003;
  n.xz = mat2(cos(spin), -sin(spin), sin(spin), cos(spin)) * n.xz;

  // Supergranulation and active regions: the large, slow structure the
  // granules sit in. Also warps the granules, so the cells are not a lattice.
  // The warp drifts with the convection clock, and the large structure is
  // read through it: plasma that visibly flows, slowly, rather than a
  // texture sliding over a ball.
  vec3 drift = vec3(u_boil * 0.012, -u_boil * 0.008, u_boil * 0.01);
  vec3 warp = vec3(noise3(n * 7.0 + 3.1 + drift), noise3(n * 7.0 + 8.7 - drift), noise3(n * 7.0 + 1.3 + drift.zxy)) - 0.5;
  float large = fbm3(n * 3.2 + warp * 0.9 + drift * 0.5);

  // Granules a dozen pixels across on a desktop: small enough to read as a
  // texture of the surface rather than a pattern on it. Lanes are soft and
  // the contrast low — at full contrast the cells read as reptile skin.
  vec2 cells = worley3(n * 56.0 + warp * 2.2, u_boil * 0.3);
  float lane = smoothstep(0.0, 0.34, cells.y - cells.x);
  float centre = 1.0 - smoothstep(0.1, 0.9, cells.x);
  float granules = pow(lane, 0.6) * (0.55 + 0.45 * centre);
  float mottle = noise3(n * 18.0 + vec3(u_boil * 0.02));

  // Fine detail is lost towards the limb, where the cells are seen edge-on
  // and a full-contrast lattice would alias into moiré.
  float detail = smoothstep(0.0, 0.45, z);
  float b = mix(0.9, 0.8 + 0.22 * granules, detail);
  b *= 0.88 + 0.16 * mottle;
  b *= 0.66 + 0.7 * large;

  // Faculae: bright patches that only show near the limb, where the darker
  // surface around them lets them through.
  float faculae = smoothstep(0.62, 0.8, fbm3(n * 9.0 + 5.0)) * (1.0 - smoothstep(0.1, 0.45, z));
  b += faculae * 0.22;

  // Limb darkening: I(μ) = 1 − u(1 − μ), with u a little stronger than the
  // real sun's 0.6 so the curvature reads at a glance — the face-on middle
  // near white, the edge a deep amber.
  float mu = z;
  b *= 0.2 + 0.8 * pow(mu, 0.8);

  // Scaled so the face-on surface sits in the saturated gold of the palette
  // and only granule tops and faculae reach its pale core: a sun that is
  // white all over reads as a lamp, not a star.
  vec3 col = ramp(b * 1.02 * u_heat);
  // Seen edge-on the surface is cooler and redder; the palette's dusk is
  // exactly that shift.
  col = mix(col, c_limb * (0.15 + 0.55 * b), (1.0 - smoothstep(0.0, 0.5, mu)) * 0.55);
  return col;
}

// Distance (in sun radii) from p = (along-limb, height) to a half-ellipse
// with semi-axes (w, h), by the usual first-order approximation f / |∇f|.
float archDistance(vec2 p, float w, float h) {
  vec2 q = p / vec2(w, h);
  float f = dot(q, q) - 1.0;
  vec2 g = 2.0 * p / vec2(w * w, h * h);
  return abs(f) / max(length(g), 1e-4);
}

void main() {
  vec2 frag = gl_FragCoord.xy;
  float R = u_sun.z;
  vec2 d = (frag - u_sun.xy) / R;
  float rho = length(d);
  float ang = atan(d.y, d.x);
  float h = rho - 1.0;
  float px = 1.0 / R;

  // --- the dark half of the page ------------------------------------------
  vec2 uv = frag / u_res;
  vec3 col = mix(c_void, c_sky, 0.55 * smoothstep(1.2, 0.0, length(uv - vec2(0.15, 0.2))));

  // Stars, sparse and faint, on their own slower parallax plane. Their grid
  // is in CSS pixels so a dense display does not get a denser sky.
  vec2 starCell = floor((frag / u_dpr + u_starShift) / 3.0);
  float s = hash12(starCell);
  float twinkle = 0.65 + 0.35 * sin(u_time * (0.6 + s * 2.0) + s * 40.0);
  col += c_star * step(0.9993, s) * twinkle * 0.32 * u_rise;

  // --- corona: the glow, with faint streamers ------------------------------
  if (h > 0.0) {
    // Noise is sampled on the circle (its direction), never on the angle:
    // atan() jumps from π to −π on one side of the sun, and a noise of the
    // angle draws a seam there — on the side that faces the form.
    vec2 dir = d / rho;
    float streamers = fbm3(vec3(dir * 2.4, h * 2.0 - u_time * 0.02));
    float reach = 0.16 * u_reach;
    float glow = exp(-h / reach) * (0.45 + 0.6 * streamers) * 0.55
               + exp(-h / 0.025) * 0.5
               + exp(-h / 0.9) * 0.12;
    col += mix(c_deep, c_surface, exp(-h / 0.05)) * glow * u_heat * u_rise;

    // Chromosphere: a thin fringe of spicules standing on the limb, their
    // fibres in screen pixels so they stay hair-thin at any window size.
    vec2 around = dir * (R / u_dpr) * 0.35;
    float fibres = noise3(vec3(around, h * R * 0.03 - u_time * 0.8));
    float fringe = exp(-h / (0.0035 + 0.0065 * fibres));
    col += mix(c_limb, c_inner, 0.4) * fringe * (0.55 + 0.6 * fibres) * u_heat * u_rise;

    // Coronal loops: bundles of three strands, plasma pulsing along each.
    for (int i = 0; i < 3; i++) {
      vec4 L = u_loops[i];
      if (L.w <= 0.001) continue;
      vec2 p = vec2(angleTo(L.x, ang) * rho, h);
      if (abs(p.x) > L.y * 1.6 || h > L.z * 1.8) continue;
      float phi = atan(p.y / L.z, p.x / L.y);          // 0..π along the arch
      float light = 0.0;
      for (int k = 0; k < 5; k++) {
        float o = float(k) - 2.0;
        float seed = float(i) * 13.0 + o * 5.0;
        // No field line is a perfect ellipse: each strand wanders a little,
        // slowly, so the bundle frays and rejoins along its length.
        float wander = (noise2(vec2(phi * 3.0 + seed, u_time * 0.15)) - 0.5) * 0.12;
        float dist = archDistance(p, L.y * (1.0 + o * 0.022), L.z * (1.0 + o * 0.04 + wander));
        float core = exp(-dist / 0.0013);
        float halo = exp(-dist / 0.012) * 0.1 + exp(-dist / 0.04) * 0.035;
        // Plasma running up one leg and down the other, in knots.
        float flow = 0.25 + 0.75 * smoothstep(0.3, 0.8, noise2(vec2(phi * 9.0 - u_time * 0.7 + seed, o * 3.1)));
        light += (core + halo) * flow * (1.0 - abs(o) * 0.18);
      }
      light *= 0.7;
      // Strongest near the footpoints, where the plasma is densest.
      light *= 0.6 + 0.4 * abs(cos(phi));
      // Footpoints root into the limb; the arch fades as it leaves it only
      // where it is seen against empty sky, never cut off by a hard line.
      light *= smoothstep(-0.002, 0.004, h);
      col += mix(c_inner, c_core, 0.4) * light * L.w * u_rise;
    }

    // Keystroke flares: a narrow jet lifting off the limb.
    for (int i = 0; i < 4; i++) {
      vec4 F = u_flares[i];
      if (F.z <= 0.001) continue;
      float a = angleTo(F.x, ang);
      float width = 0.006 + 0.01 * F.y;
      float jet = exp(-(a * a) / (width * width)) * exp(-h / (0.012 + 0.07 * F.y));
      float wisp = 0.6 + 0.4 * noise2(vec2(a * 400.0 + F.w, h * 60.0 - u_time * 3.0));
      col += mix(c_inner, c_core, 0.6) * jet * wisp * F.z * 1.4;
    }
  }

  // --- the surface, with its edge anti-aliased and fringed like a lens -----
  if (rho < 1.0 + 2.0 * px) {
    vec3 sun = surface(d, min(rho, 1.0)) * u_rise;
    // Brightening at the footpoint of each keystroke flare.
    for (int i = 0; i < 4; i++) {
      vec4 F = u_flares[i];
      float a = angleTo(F.x, ang);
      sun += c_core * exp(-(a * a) / 0.0009) * exp(-max(0.0, -h) / 0.01) * F.z * 0.5;
    }
    // Red slightly outside, blue slightly inside, growing towards the
    // screen's edges: the fringe a real long lens gives a bright limb.
    float ca = 0.9 * px * (0.5 + length(uv - 0.5));
    vec3 edge = vec3(
      smoothstep(1.0 + ca, 1.0 + ca - 1.5 * px, rho),
      smoothstep(1.0, 1.0 - 1.5 * px, rho),
      smoothstep(1.0 - ca, 1.0 - ca - 1.5 * px, rho));
    col = mix(col, sun, edge);
  }

  // A refusal reddens everything that burns, not the dark around it.
  float lum = dot(col, vec3(0.299, 0.587, 0.114));
  col = mix(col, c_error * lum * 1.35, u_error * 0.5);

  // The dark closing in at the end of the success dive.
  col = mix(col, c_void, u_dark);

  // Grain. Not only a look: a dark gradient this smooth bands into visible
  // rings on an 8-bit panel, and half a code value of noise dissolves them.
  float grain = hash12(frag + fract(u_time * 7.0) * 311.0) - 0.5;
  col += grain * 0.028;

  gl_FragColor = vec4(clamp(col, 0.0, 1.0), 1.0);
}
`
