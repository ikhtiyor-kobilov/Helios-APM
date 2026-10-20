/*
 * The service graph's shaders. Five programs, one draw call each:
 *
 *   nodes      point sprites drawn as a signed distance field: a hot core, a
 *              soft halo, orbital rings on a database, a thin ring on a
 *              gateway. Breathing, failure, focus and the intro are all
 *              computed here from a handful of uniforms.
 *   edges      line segments along each connection's curve, with a shimmer
 *              running caller → callee and the failure wave running back.
 *   traffic    the particles: each carries its curve's three control points
 *              and walks it in the vertex shader, so moving thousands of them
 *              costs one uniform per frame. A trail is the same particle
 *              drawn again a little behind, smaller and dimmer.
 *   ring       one sprite: the pressure ring of a failure, or a burst.
 *   dust       the faint motes that give the space between nodes a depth.
 *
 * Everything is additive with no depth writes: light adds up, and nothing
 * has to be sorted back to front.
 */

import { FAIL, FAIL_GLSL } from './motion'

const COLOURS = /* glsl */ `
uniform vec3 uCBlue;
uniform vec3 uCCyan;
uniform vec3 uCIce;
uniform vec3 uCGold;
uniform vec3 uCRed;
uniform vec3 uCHaze;
`

/** Shared by every program that moves with the scene. */
const COMMON = /* glsl */ `
${FAIL_GLSL}
${COLOURS}
uniform float uTime;
uniform float uFlow;
uniform float uGlow;
uniform float uPx;
uniform float uIntro;
uniform float uFade;
uniform float uFlood;
uniform float uFocusNode;
uniform float uFocusMix;
uniform float uEmph;
uniform vec3 uRoutes;

float routeGlow(float route) {
  return route < -0.5 ? 0.0 : route < 0.5 ? uRoutes.x : route < 1.5 ? uRoutes.y : uRoutes.z;
}
float isNode(float a) { return 1.0 - step(0.5, abs(a - uFocusNode)); }
// Far things fade into the dark rather than ending at a wall.
float fog(float depth) { return 1.0 - 0.88 * smoothstep(18.0, 50.0, depth); }
`

export const NODE_VERT = /* glsl */ `
${COMMON}
attribute float aSize;
attribute float aKind;
attribute float aRate;
attribute float aPhase;
attribute float aHop;
attribute float aIndex;
attribute float aFocus;
attribute float aBorn;
attribute float aRoute;
varying vec3 vColor;
varying float vAlpha;
varying float vKind;
varying float vSpin;
varying float vHot;

void main() {
  vec4 mv = modelViewMatrix * vec4(position, 1.0);
  float depth = max(0.5, -mv.z);
  // Two incommensurate sines: a pulse that never repeats exactly.
  float breathe = 0.8 + 0.14 * sin(uTime * aRate + aPhase) + 0.06 * sin(uTime * aRate * 2.31 + aPhase * 1.7);
  float red = failRed(aHop);
  float me = isNode(aIndex) * uFocusMix;
  float near = aFocus * uFocusMix;
  float born = smoothstep(aBorn, aBorn + 0.7, uIntro);

  vec3 c = aKind < 0.5 ? mix(uCCyan, uCBlue, 0.5)
         : aKind < 1.5 ? uCCyan
         : aKind < 2.5 ? mix(uCCyan, uCIce, 0.3)
         : aKind < 3.5 ? uCBlue
         : aKind < 4.5 ? mix(uCBlue, uCIce, 0.3)
         : uCHaze;
  c = mix(c, uCGold, uFlood * (aRoute > -0.5 ? 0.9 : 0.3) + routeGlow(aRoute) * 0.25);
  c = mix(c, uCRed, clamp(red * 1.25, 0.0, 1.0));

  float size = aSize * (1.0 + 0.5 * red + 0.4 * me + 0.15 * near) * (0.4 + 0.6 * born);
  gl_PointSize = clamp(size * uPx / depth, 1.5, 240.0);

  float weight = aKind < 0.5 ? 0.5 : aKind > 4.5 ? 0.4 : 1.0;
  // While something is focused the rest of the graph steps back.
  float dim = 1.0 - uFocusMix * 0.5 * (1.0 - max(isNode(aIndex), aFocus));
  vAlpha = born * fog(depth) * breathe * weight * dim * uGlow * (1.0 - uFade) * (1.0 + 0.5 * red + 0.4 * me);
  vColor = c;
  vKind = aKind;
  vSpin = uTime * (0.22 + 0.08 * aRate) + aPhase;
  vHot = red;
  gl_Position = projectionMatrix * mv;
}
`

export const NODE_FRAG = /* glsl */ `
varying vec3 vColor;
varying float vAlpha;
varying float vKind;
varying float vSpin;
varying float vHot;

mat2 turn(float a) { float s = sin(a), c = cos(a); return mat2(c, -s, s, c); }

void main() {
  vec2 p = gl_PointCoord * 2.0 - 1.0;
  float r = length(p);
  if (r > 1.0) discard;
  float body = 1.0 - smoothstep(0.07, 0.13, r);
  float halo = exp(-r * r * 12.0) * 0.55 + exp(-r * 5.0) * 0.1;
  float a = body + halo;
  if (vKind > 3.5 && vKind < 4.5) {
    // A database: two tilted orbits turning at different rates — a store
    // with something always moving through it.
    vec2 q = turn(vSpin) * p;
    q.y /= 0.3;
    vec2 q2 = turn(-vSpin * 0.7 + 1.3) * p;
    q2.y /= 0.42;
    a += (1.0 - smoothstep(0.0, 0.05, abs(length(q) - 0.7))) * 0.5;
    a += (1.0 - smoothstep(0.0, 0.04, abs(length(q2) - 0.56))) * 0.28;
  } else if (vKind > 2.5 && vKind < 3.5) {
    a += (1.0 - smoothstep(0.0, 0.03, abs(r - 0.32))) * 0.4;
  }
  // A failing node's halo spreads: the light around it is what is read
  // first from across the screen.
  a += vHot * exp(-r * r * 4.0) * 0.35;
  vec3 col = mix(vColor, vec3(1.0), body * 0.6);
  gl_FragColor = vec4(col, a * vAlpha);
}
`

export const EDGE_VERT = /* glsl */ `
${COMMON}
attribute float aT;
attribute float aFrom;
attribute float aTo;
attribute float aHop;
attribute float aRoute;
attribute float aWeight;
varying vec3 vColor;
varying float vAlpha;

void main() {
  vec4 mv = modelViewMatrix * vec4(position, 1.0);
  float depth = max(0.5, -mv.z);
  float shimmer = pow(0.5 + 0.5 * sin(aT * 9.0 - uFlow * (2.5 + aWeight * 3.0) + aFrom * 1.7), 10.0);

  // The failure wave runs callee → caller: from this edge's far end back.
  float w = (uFailT - failArrival(aHop)) / ${FAIL.hop.toFixed(4)};
  float back = 1.0 - aT;
  float front = aHop < -0.5 ? 0.0 : exp(-pow((back - w) * 6.0, 2.0)) * step(0.0, w) * (1.0 - step(1.2, w));
  // Behind the front the edge stays warm while its caller does.
  float behind = aHop < -0.5 ? 0.0 : failRed(aHop + 1.0) * 0.5 * step(back, w + 0.1);
  float red = clamp(front + behind, 0.0, 1.0);

  float gold = routeGlow(aRoute);
  float focused = max(isNode(aFrom), isNode(aTo));
  vec3 c = mix(uCBlue, uCCyan, shimmer);
  c = mix(c, uCGold, clamp(gold + uFlood, 0.0, 1.0) * 0.85);
  c = mix(c, uCRed, red);
  float dim = 1.0 - uFocusMix * 0.55 * (1.0 - focused);
  float lit = 0.05 + 0.13 * aWeight + shimmer * 0.25 * aWeight + gold * 0.3 + red * 0.75 + focused * uFocusMix * 0.45 + uFlood * 0.2;
  vAlpha = lit * smoothstep(0.2, 1.4, uIntro) * fog(depth) * dim * uGlow * (1.0 - uFade);
  vColor = c;
  gl_Position = projectionMatrix * mv;
}
`

export const FLAT_FRAG = /* glsl */ `
varying vec3 vColor;
varying float vAlpha;
void main() { gl_FragColor = vec4(vColor, vAlpha); }
`

export const TRAFFIC_VERT = /* glsl */ `
${COMMON}
// Packed: WebGL guarantees only 16 attributes, and some drivers count
// three's own against that. position is the curve's start.
attribute vec3 aB;
attribute vec3 aC;
attribute vec4 aMotion; // seed, speed, lag, trail
attribute vec4 aPath;   // from, to, route, seg
attribute vec2 aMeta;   // route length, brightness
attribute float aHop;
varying vec3 vColor;
varying float vAlpha;

void main() {
  vec3 aA = position;
  float aSeed = aMotion.x, aSpeed = aMotion.y, aLag = aMotion.z, aTrail = aMotion.w;
  float aFrom = aPath.x, aTo = aPath.y, aRoute = aPath.z, aSeg = aPath.w;
  float aLen = aMeta.x, aBright = aMeta.y;
  bool golden = aRoute > -0.5;
  float u;
  float vis;
  if (!golden) {
    u = fract(aSeed + uFlow * aSpeed) - aLag;
    // Faded in and out at the ends of the edge: a particle that wraps from
    // the callee back to the caller does so invisibly, never as a jump.
    vis = smoothstep(0.0, 0.08, u) * (1.0 - smoothstep(0.9, 1.0, u));
  } else {
    // A golden request walks its whole route: s is how many hops along it
    // is, and this copy is drawn only on its own hop.
    float s = fract(aSeed + uFlow * aSpeed / aLen) * aLen - aLag;
    u = s - aSeg;
    vis = step(0.0, u) * step(u, 1.0) * smoothstep(0.0, 0.25, s) * (1.0 - smoothstep(aLen - 0.25, aLen, s));
  }
  u = clamp(u, 0.0, 1.0);
  vec3 pos = mix(mix(aA, aC, u), mix(aC, aB, u), u);
  vec4 mv = modelViewMatrix * vec4(pos, 1.0);
  float depth = max(0.5, -mv.z);

  float focused = max(isNode(aFrom), isNode(aTo)) * uFocusMix;
  float red = aHop < -0.5 ? 0.0 : clamp(failRed(aHop + 1.0) * 0.9, 0.0, 1.0);
  float gold = routeGlow(aRoute);
  vec3 c = golden ? uCGold : mix(uCBlue, uCCyan, aBright);
  c = mix(c, uCGold, uFlood * 0.8);
  c = mix(c, uCRed, red);

  float size = (golden ? 0.24 : 0.12) * (0.4 + 0.6 * aTrail) * (1.0 + focused * uEmph * 0.5);
  gl_PointSize = clamp(size * uPx / depth, 1.0, 20.0);
  float dim = 1.0 - uFocusMix * 0.5 * (1.0 - max(isNode(aFrom), isNode(aTo)));
  float level = golden ? 0.25 + 0.95 * gold + uFlood * 0.5 : 0.4 + 0.5 * aBright;
  vAlpha = vis * aTrail * aTrail * level * fog(depth) * smoothstep(0.6, 1.6, uIntro) * dim * uGlow * (1.0 - uFade) * (1.0 + focused * uEmph);
  vColor = c;
  gl_Position = projectionMatrix * mv;
}
`

export const DOT_FRAG = /* glsl */ `
varying vec3 vColor;
varying float vAlpha;
void main() {
  vec2 p = gl_PointCoord * 2.0 - 1.0;
  float r2 = dot(p, p);
  if (r2 > 1.0) discard;
  float core = 1.0 - smoothstep(0.0, 0.16, r2);
  float a = exp(-r2 * 6.0) * 0.6 + core * 0.7;
  gl_FragColor = vec4(mix(vColor, vec3(1.0), core * 0.55), a * vAlpha);
}
`

export const RING_VERT = /* glsl */ `
uniform float uPx;
uniform float uSize;
void main() {
  vec4 mv = modelViewMatrix * vec4(position, 1.0);
  gl_PointSize = clamp(uSize * uPx / max(0.5, -mv.z), 1.0, 512.0);
  gl_Position = projectionMatrix * mv;
}
`

export const RING_FRAG = /* glsl */ `
uniform vec3 uColor;
uniform float uRadius;
uniform float uAlpha;
void main() {
  vec2 p = gl_PointCoord * 2.0 - 1.0;
  float r = length(p);
  if (r > 1.0) discard;
  float band = 1.0 - smoothstep(0.0, 0.035, abs(r - uRadius));
  float wake = smoothstep(uRadius - 0.3, uRadius, r) * (1.0 - step(uRadius, r)) * 0.18;
  gl_FragColor = vec4(uColor, (band * 0.85 + wake) * uAlpha);
}
`

export const DUST_VERT = /* glsl */ `
${COLOURS}
uniform float uTime;
uniform float uPx;
uniform float uIntro;
uniform float uFade;
attribute float aSeed;
varying vec3 vColor;
varying float vAlpha;
void main() {
  vec3 drift = vec3(sin(uTime * 0.07 + aSeed * 6.3) * 0.8, sin(uTime * 0.05 + aSeed * 4.1) * 0.5, cos(uTime * 0.06 + aSeed * 5.7) * 0.8);
  vec4 mv = modelViewMatrix * vec4(position + drift, 1.0);
  float depth = max(0.5, -mv.z);
  gl_PointSize = clamp(0.07 * uPx / depth, 1.0, 3.5);
  float twinkle = 0.55 + 0.45 * sin(uTime * 0.4 + aSeed * 20.0);
  vAlpha = 0.3 * twinkle * (1.0 - 0.85 * smoothstep(14.0, 50.0, depth)) * smoothstep(0.0, 1.5, uIntro) * (1.0 - uFade);
  vColor = mix(uCIce, uCBlue, fract(aSeed * 7.0));
  gl_Position = projectionMatrix * mv;
}
`
