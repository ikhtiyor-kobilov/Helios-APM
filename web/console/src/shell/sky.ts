/*
 * What the sky is doing where the reader is sitting.
 *
 * The console keeps the reader's day, so it has to know when that is. Fixed
 * hours are wrong most of the year: in Tashkent the sun sets near five in
 * December and near eight in June. So this is the sun's real height, from the
 * date and a place, and the phases are read off it: twilight is the sun within
 * six degrees of the horizon, which is the civil twilight an almanac means.
 *
 * The place comes from the browser's time zone. Asking for a location would be a
 * permission prompt, on a console, to decide the colour of a page. A zone is
 * enough: an error of a few degrees moves sunset by minutes, and the change it
 * decides is a slow one.
 */

export type SkyPhase = 'dawn' | 'day' | 'dusk' | 'night'

export interface Place {
  lat: number
  lon: number
}

/** How far from the horizon, in degrees, twilight reaches on either side. */
export const TWILIGHT_DEGREES = 6

/* Where the zone's own city is, for the zones the sun would otherwise be well
   off in: the ones this console is read in, and the southern ones whose seasons
   the region's latitude would turn upside down. */
const ZONES: Record<string, Place> = {
  'Asia/Tashkent': { lat: 41.3, lon: 69.3 },
  'Asia/Samarkand': { lat: 39.7, lon: 67 },
  'Asia/Almaty': { lat: 43.2, lon: 76.9 },
  'Asia/Bishkek': { lat: 42.9, lon: 74.6 },
  'Asia/Dushanbe': { lat: 38.6, lon: 68.8 },
  'Asia/Ashgabat': { lat: 37.9, lon: 58.4 },
  'Europe/Moscow': { lat: 55.8, lon: 37.6 },
  'America/Sao_Paulo': { lat: -23.5, lon: -46.6 },
  'America/Argentina/Buenos_Aires': { lat: -34.6, lon: -58.4 },
  'America/Santiago': { lat: -33.4, lon: -70.7 },
  'America/Lima': { lat: -12, lon: -77 },
  'Africa/Johannesburg': { lat: -26.2, lon: 28 },
  'Pacific/Auckland': { lat: -36.8, lon: 174.8 },
}

const REGION_LATITUDE: Record<string, number> = {
  Asia: 35,
  Europe: 50,
  America: 38,
  Africa: 5,
  Australia: -30,
  Pacific: -15,
  Atlantic: 30,
  Indian: -10,
  Antarctica: -70,
  Arctic: 75,
}

const DEFAULT_LATITUDE = 35

/** Where to take the sun from, for a time zone and its standard offset. */
export function placeForZone(zone: string, standardOffsetHours: number): Place {
  const known = ZONES[zone]
  if (known) return known
  const region = zone.split('/')[0] ?? ''
  return { lat: REGION_LATITUDE[region] ?? DEFAULT_LATITUDE, lon: standardOffsetHours * 15 }
}

/** The reader's place. The standard offset, because daylight saving moves a
 *  clock and not a city. */
export function readerPlace(at: Date = new Date()): Place {
  const year = at.getFullYear()
  const minutesWest = Math.max(new Date(year, 0, 1).getTimezoneOffset(), new Date(year, 6, 1).getTimezoneOffset())
  return placeForZone(Intl.DateTimeFormat().resolvedOptions().timeZone, -minutesWest / 60)
}

const RAD = Math.PI / 180
const J2000 = Date.UTC(2000, 0, 1, 12)

export interface Sun {
  /** Degrees above the horizon; negative below it. */
  elevation: number
  /** Before the sun's highest point of the day. */
  rising: boolean
  /** Hour angle in radians: zero at noon, negative before it. */
  hourAngle: number
}

/** The sun's position, by the almanac's low-precision formulae: good to a small
 *  fraction of a degree for centuries either side of 2000. */
export function sunAt(at: Date, place: Place): Sun {
  const days = (at.getTime() - J2000) / 86_400_000
  const anomaly = (357.529 + 0.98560028 * days) * RAD
  const meanLongitude = 280.459 + 0.98564736 * days
  const longitude = (meanLongitude + 1.915 * Math.sin(anomaly) + 0.02 * Math.sin(2 * anomaly)) * RAD
  const obliquity = (23.439 - 0.00000036 * days) * RAD

  const declination = Math.asin(Math.sin(obliquity) * Math.sin(longitude))
  const rightAscension = Math.atan2(Math.cos(obliquity) * Math.sin(longitude), Math.cos(longitude))
  const siderealDegrees = 280.46061837 + 360.98564736629 * days
  const hourAngle = (siderealDegrees + place.lon) * RAD - rightAscension

  const lat = place.lat * RAD
  const elevation = Math.asin(Math.sin(lat) * Math.sin(declination) + Math.cos(lat) * Math.cos(declination) * Math.cos(hourAngle))
  return { elevation: elevation / RAD, rising: Math.sin(hourAngle) < 0, hourAngle: Math.atan2(Math.sin(hourAngle), Math.cos(hourAngle)) }
}

export function skyPhase(at: Date, place: Place = readerPlace(at)): SkyPhase {
  const { elevation, rising } = sunAt(at, place)
  if (elevation >= TWILIGHT_DEGREES) return 'day'
  if (elevation <= -TWILIGHT_DEGREES) return 'night'
  return rising ? 'dawn' : 'dusk'
}

/* A known new moon and the length of the moon's cycle. */
const NEW_MOON = Date.UTC(2000, 0, 6, 18, 14)
const SYNODIC_DAYS = 29.530588

/** How far through its cycle the moon is: 0 new, 0.5 full, back to 1. */
export function moonPhase(at: Date): number {
  const days = (at.getTime() - NEW_MOON) / 86_400_000
  return ((days % SYNODIC_DAYS) + SYNODIC_DAYS) % SYNODIC_DAYS / SYNODIC_DAYS
}

/** How much of the moon's face is lit, 0 to 1. */
export function moonLight(phase: number): number {
  return (1 - Math.cos(2 * Math.PI * phase)) / 2
}
