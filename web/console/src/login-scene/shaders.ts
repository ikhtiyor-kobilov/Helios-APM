/*
 * GLSL for the login eclipse.
 *
 * Written against RawShaderMaterial, so three.js injects nothing: no colour-
 * space conversion, no tone mapping chunk. The token colours are sRGB values
 * meant to be shown as they are, the same as they are in CSS, and a
 * conversion here would make the corona a different gold from the button
 * under it.
 *
 * Every length is in units of the moon's radius, so the whole picture scales
 * with the card it sits behind rather than with the window.
 */

const NOISE = /* glsl */ `
float hash12(vec2 p) {
  vec3 p3 = fract(vec3(p.xyx) * 0.1031);
  p3 += dot(p3, p3.yzx + 33.33);
  return fract((p3.x + p3.y) * p3.z);
}

float noise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = fract(p);
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash12(i), hash12(i + vec2(1.0, 0.0)), u.x),
             mix(hash12(i + vec2(0.0, 1.0)), hash12(i + vec2(1.0, 1.0)), u.x), u.y);
}

float fbm(vec2 p) {
  float v = 0.0;
  float a = 0.5;
  for (int i = 0; i < 5; i++) {
    v += a * noise(p);
    p = p * 2.03 + vec2(17.1, 9.2);
    a *= 0.5;
  }
  return v;
}
`

/** One oversized triangle covering the viewport: no quad seam down the
 *  diagonal, and three vertices instead of six. */
export const CORONA_VERTEX = /* glsl */ `
precision highp float;
attribute vec3 position;
void main() {
  gl_Position = vec4(position.xy, 0.0, 1.0);
}
`

export const CORONA_FRAGMENT = /* glsl */ `
precision highp float;

uniform vec2 u_res;
uniform float u_dpr;
uniform vec3 u_moon;      // centre (device px, GL origin) and radius (device px)
uniform vec2 u_sun;       // the sun's centre; it drifts against the pointer
uniform float u_time;
uniform float u_flow;     // flow time: integrated, so a speed change never jumps
uniform float u_reach;
uniform float u_heat;
uniform float u_breath;
uniform float u_error;
uniform float u_errorAge;
uniform vec2 u_pulses[4]; // (angle, glow) per recent keystroke
uniform float u_ringAngle;
uniform float u_ring;
uniform float u_total;

uniform vec3 c_void;
uniform vec3 c_sky;
uniform vec3 c_core;
uniform vec3 c_inner;
uniform vec3 c_corona;
uniform vec3 c_outer;
uniform vec3 c_star;
uniform vec3 c_error;

${NOISE}

// Limb to edge: white-gold at the chromosphere, burning down through the
// solar ramp to the darkest gold before it meets the sky.
vec3 ramp(float t) {
  vec3 c = mix(c_core, c_inner, smoothstep(0.0, 0.06, t));
  c = mix(c, c_corona, smoothstep(0.04, 0.25, t));
  return mix(c, c_outer, smoothstep(0.2, 0.7, t));
}

void main() {
  vec2 frag = gl_FragCoord.xy;
  float R = u_moon.z;
  vec2 ps = (frag - u_sun) / R;
  float rs = length(ps);
  vec2 dir = ps / max(rs, 1e-4);
  float h = max(rs - 1.0, 0.0);

  // The sky: the page ground, sinking to void at the edges.
  vec2 q = (frag - 0.5 * u_res) / max(u_res.x, u_res.y);
  vec3 col = mix(c_sky, c_void, smoothstep(0.1, 0.75, length(q)));

  // Stars, sparse and slow, washed out near the corona the way real ones are.
  vec2 cell = floor(frag / (2.0 * u_dpr));
  float s = hash12(cell);
  float star = step(0.9975, s) * (0.55 + 0.45 * sin(u_time * (0.6 + s * 2.0) + s * 40.0));
  col += c_star * star * 0.35 * smoothstep(1.3, 3.0, rs);

  // The corona. Sampling noise on the unit circle (dir) rather than on the
  // angle avoids the seam atan() leaves at ±pi.
  float breath = 1.0 + 0.07 * u_breath * sin(u_time * 0.9);
  float streams = fbm(dir * 2.6 + vec2(u_time * 0.015, -u_time * 0.01));
  float rays = pow(noise(dir * 26.0 + u_time * 0.03), 3.0);
  // Texture that drifts inward as flow time advances: spans falling in.
  float inflow = fbm(dir * 5.0 + vec2(h * 3.5 + u_flow * 0.35));
  float extent = 0.42 * u_reach * breath * (0.45 + 1.1 * streams + 0.6 * rays);
  float I = exp(-h / max(extent, 0.02)) * (0.55 + 0.45 * inflow) * u_heat;
  // The chromosphere: a ring a few pixels thin, the brightest thing on screen.
  I += exp(-h * R / (3.0 * u_dpr)) * 1.4 * u_heat;
  vec3 corona = ramp(h / (0.9 * u_reach)) * I;

  // A refusal: the corona goes the error colour and a ripple runs outward.
  float ripple = exp(-pow((rs - 1.0 - u_errorAge * 1.4) * 14.0, 2.0)) * u_error;
  corona = mix(corona, c_error * (I + 0.2), u_error * 0.8);
  corona += c_error * ripple * 0.8;

  // Keystrokes: arcs of light running along the limb.
  float angle = atan(dir.y, dir.x);
  for (int i = 0; i < 4; i++) {
    float d = angle - u_pulses[i].x;
    d = atan(sin(d), cos(d));
    float arc = exp(-d * d / 0.02) * exp(-h * R / (10.0 * u_dpr));
    corona += c_core * arc * u_pulses[i].y * 1.6;
  }

  // Soft-clip, so the chromosphere saturates to white-gold instead of
  // clipping to a flat band. Near-black values pass almost unchanged.
  col = 1.0 - exp(-(col + corona) * 1.1);

  // The moon, with the faintest earthshine at its rim so it reads as a body
  // and not a hole.
  vec2 pm = (frag - u_moon.xy) / R;
  float rm = length(pm);
  float disc = 1.0 - smoothstep(1.0 - 1.5 / R, 1.0, rm);
  vec3 face = mix(c_void, c_star, 0.035 * smoothstep(0.6, 1.0, rm));
  col = mix(col, face, disc);

  // The diamond ring: one bead of sunlight at the limb, its halo, and the
  // horizontal streak a lens would give it. Added after the moon on purpose:
  // it is glare in the eye, not light behind the disc, and a bead the moon
  // half-covers reads as a smudge.
  vec2 bead = u_sun + vec2(cos(u_ringAngle), sin(u_ringAngle)) * R;
  vec2 db = (frag - bead) / R;
  float ring = exp(-length(db) / 0.04) * 3.0
             + exp(-length(db) / 0.22) * 0.9
             + exp(-abs(db.y) / 0.006) * exp(-abs(db.x) / 1.2) * 0.8;
  col += (1.0 - col) * (1.0 - exp(-c_core * ring * u_ring * 1.4));

  gl_FragColor = vec4(mix(col, c_void, u_total), 1.0);
}
`

/*
 * Spans. Each point is one span of a trace; the spans of a trace share an
 * orbit and follow one another in, a few hundredths of a lifetime apart, so
 * the eye reads short chains rather than dust.
 */
export const SPAN_VERTEX = /* glsl */ `
precision highp float;
attribute vec3 position;  // unused: the orbit is computed, not stored
attribute vec4 a_seed;    // start angle, orbit radius, speed, phase
attribute float a_size;

uniform vec2 u_res;
uniform float u_dpr;
uniform vec3 u_moon;
uniform vec2 u_sun;
uniform float u_flow;
uniform float u_total;

varying float v_fall;
varying float v_alpha;

void main() {
  float life = fract(u_flow * 0.07 * a_seed.z + a_seed.w);
  float fall = life * life;  // slow far out, accelerating as it nears the sun
  float r = mix(a_seed.y, 1.0, fall);
  float ang = a_seed.x + fall * 0.9;
  vec2 p = u_sun + vec2(cos(ang), sin(ang)) * r * u_moon.z;
  gl_Position = vec4(p / u_res * 2.0 - 1.0, 0.0, 1.0);

  // Behind the moon a span is hidden like the sun is.
  float occluded = smoothstep(1.0, 1.04, length(p - u_moon.xy) / u_moon.z);
  v_fall = fall;
  v_alpha = smoothstep(0.0, 0.15, life) * (1.0 - smoothstep(0.9, 1.0, life))
          * occluded * (1.0 - u_total);
  gl_PointSize = a_size * u_dpr * mix(1.0, 0.55, fall);
}
`

export const SPAN_FRAGMENT = /* glsl */ `
precision highp float;
uniform vec3 c_span;
uniform vec3 c_core;
varying float v_fall;
varying float v_alpha;

void main() {
  float d = length(gl_PointCoord - 0.5);
  float a = exp(-d * d * 18.0) * v_alpha;
  // Telemetry is cool until the sun takes it.
  gl_FragColor = vec4(mix(c_span, c_core, smoothstep(0.4, 1.0, v_fall)), a);
}
`
