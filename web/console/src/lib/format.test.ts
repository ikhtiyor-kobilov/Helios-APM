import { afterEach, describe, expect, it } from 'vitest'

import {
  formatBytes,
  formatCount,
  formatDay,
  formatDecimal,
  formatDurationNs,
  formatMetricReading,
  formatPercent,
  formatPerMinute,
  formatRate,
  formatRateBeside,
  formatClock,
  formatRelative,
  formatSpan,
  isSetTime,
  perMinuteUnit,
  shortId,
} from './format'

describe('formatDurationNs', () => {
  it('picks the unit the magnitude deserves', () => {
    expect(formatDurationNs(0)).toBe('0')
    expect(formatDurationNs(420)).toBe('420 ns')
    expect(formatDurationNs(1_500)).toBe('1.5 µs')
    expect(formatDurationNs(2_400_000)).toBe('2.4 ms')
    expect(formatDurationNs(1_250_000_000)).toBe('1.25 s')
  })

  it('splits long durations into two units', () => {
    expect(formatDurationNs(90 * 1e9)).toBe('1m 30s')
    expect(formatDurationNs(120 * 1e9)).toBe('2m')
    expect(formatDurationNs(3 * 3600 * 1e9 + 30 * 60 * 1e9)).toBe('3h 30m')
  })

  it('refuses to invent a number it does not have', () => {
    expect(formatDurationNs(Number.NaN)).toBe('—')
    expect(formatDurationNs(-1)).toBe('—')
  })
})

describe('formatPercent', () => {
  it('never rounds a failing service down to zero', () => {
    expect(formatPercent(0)).toBe('0%')
    expect(formatPercent(0.00004)).toBe('<0.01%')
    expect(formatPercent(0.0012)).toBe('0.12%')
    expect(formatPercent(0.052)).toBe('5.2%')
    expect(formatPercent(0.5)).toBe('50%')
  })
})

describe('formatRate', () => {
  it('keeps sub-unit rates distinguishable from silence', () => {
    expect(formatRate(0)).toBe('0')
    expect(formatRate(0.004)).toBe('14/h')
    expect(formatRate(0.0005)).toBe('1.8/h')
    // One call in a day is a rate, not zero: '0/h' beside a row that has calls
    // says the row is empty.
    expect(formatRate(1 / 86_400)).toBe('1/d')
    expect(formatRate(1 / (7 * 86_400))).toBe('0.1/d')
    expect(formatRate(1 / (30 * 86_400))).toBe('<0.1/d')
    expect(formatRate(0.42)).toBe('25/min')
    expect(formatRate(0.05)).toBe('3/min')
    expect(formatRate(2.5)).toBe('2.50/s')
    expect(formatRate(41.6)).toBe('41.6/s')
  })
})

describe('formatRateBeside', () => {
  it('takes the unit of the slower of the two rates', () => {
    expect([formatRateBeside(0.917, 1.51), formatRateBeside(1.51, 0.917)]).toEqual(['55/min', '91/min'])
    expect([formatRateBeside(0.004, 5), formatRateBeside(5, 0.004)]).toEqual(['14/h', '18k/h'])
    expect([formatRateBeside(2, 40), formatRateBeside(40, 2)]).toEqual(['2.00/s', '40.0/s'])
  })

  it('leaves a rate its own unit beside silence or nothing', () => {
    expect([formatRateBeside(0, 1.51), formatRateBeside(1.51, 0), formatRateBeside(1.51)]).toEqual(['0', '1.51/s', '1.51/s'])
  })
})

describe('formatPerMinute', () => {
  it('keeps a decimal below ten and never rounds calls away to zero', () => {
    expect(formatPerMinute(0)).toBe('0')
    expect(formatPerMinute(0.4)).toBe('0.4')
    expect(formatPerMinute(0.01)).toBe('<0.1')
    expect(formatPerMinute(5)).toBe('5')
    expect(formatPerMinute(9.48)).toBe('9.5')
    expect(formatPerMinute(52)).toBe('52')
    expect(formatPerMinute(12_300)).toBe('12.3k')
  })
})

describe('formatCount', () => {
  it('is exact below a thousand and abbreviated above it', () => {
    expect(formatCount(0)).toBe('0')
    expect(formatCount(942)).toBe('942')
    expect(formatCount(1_240)).toBe('1.24k')
    expect(formatCount(3_400_000)).toBe('3.4M')
  })
})

describe('formatRelative', () => {
  const now = new Date('2026-08-31T12:00:00Z')

  // Go writes an unset time.Time as its zero value rather than leaving the
  // field out, and "739885d ago" is how that read on the evidence cards.
  it("reads Go's zero time as no time at all", () => {
    expect(formatRelative('0001-01-01T00:00:00Z', now)).toBe('—')
    expect(isSetTime('0001-01-01T00:00:00Z')).toBe(false)
    expect(isSetTime(undefined)).toBe(false)
    expect(isSetTime('2026-08-31T11:00:00Z')).toBe(true)
  })

  it('reads as an age, not a timestamp', () => {
    expect(formatRelative('2026-08-31T11:59:58Z', now)).toBe('just now')
    expect(formatRelative('2026-08-31T11:59:20Z', now)).toBe('40s ago')
    expect(formatRelative('2026-08-31T11:30:00Z', now)).toBe('30m ago')
    expect(formatRelative('2026-08-31T06:00:00Z', now)).toBe('6h ago')
    expect(formatRelative('2026-08-28T12:00:00Z', now)).toBe('3d ago')
  })

  // A silence said it ended "in the future".
  it('says how long until, for what is still to come', () => {
    expect(formatRelative('2026-08-31T12:05:00Z', now)).toBe('in 5m')
    expect(formatRelative('2026-08-31T14:30:00Z', now)).toBe('in 2h')
    expect(formatRelative('2026-09-07T12:00:00Z', now, 'uz')).toBe('7 kun keyin')
    expect(formatRelative('2026-09-07T12:00:00Z', now, 'ru')).toBe('через 7 д')
  })

  it('takes a clock a moment behind the data as now', () => {
    expect(formatRelative('2026-08-31T12:00:03Z', now)).toBe('just now')
  })
})

describe('formatClock', () => {
  // A 24-hour window's list sorted by duration put "06:00:01" above
  // "19:15:01" from the evening before; nothing said which day either was.
  const now = new Date(2026, 10, 26, 14, 35, 0)

  it('gives the time alone for today', () => {
    expect(formatClock(new Date(2026, 10, 26, 6, 0, 1), now)).toBe('06:00:01')
  })

  it('puts the day in front of a time from another day', () => {
    const then = new Date(2026, 10, 25, 19, 15, 1)
    expect(formatClock(then, now)).toBe('Nov 25 19:15:01')
  })

  it('stops at the minute for an axis', () => {
    expect(formatClock(new Date(2026, 10, 26, 20, 52, 49), now, false)).toBe('20:52')
  })
})

describe('shortId', () => {
  it('shortens only what is too long', () => {
    expect(shortId('abcd', 8)).toBe('abcd')
    expect(shortId('0123456789abcdef', 8)).toBe('01234567…')
  })
})

describe('formatRelative in the reader language', () => {
  const now = new Date('2026-10-11T12:00:00Z')
  it('speaks Uzbek and Russian compactly, and English by default', () => {
    expect(formatRelative('2026-10-11T11:37:00Z', now, 'uz')).toBe('23 daq oldin')
    expect(formatRelative('2026-09-27T12:00:00Z', now, 'ru')).toBe('14 д назад')
    expect(formatRelative('2026-10-11T11:37:00Z', now, 'en')).toBe('23m ago')
    expect(formatRelative('2026-10-11T11:37:00Z', now, 'xx')).toBe('23m ago')
  })
})


describe('rate units in the reader language', () => {
  afterEach(() => {
    document.documentElement.lang = ''
  })

  // prod uz: the map said "/daq" and the panel beside it "/min".
  it('names the time unit of a rate in the reader’s words', () => {
    document.documentElement.lang = 'uz'
    expect([formatRate(2.5), formatRate(0.02), formatRate(0.0005), formatRate(1 / 86_400), perMinuteUnit()]).toEqual([
      '2,50/s', '1,2/daq', '1,8/soat', '1/kun', '/daq',
    ])
    document.documentElement.lang = 'ru'
    expect([formatRate(2.5), formatRate(0.02), formatRate(0.0005), formatRate(1 / 86_400), perMinuteUnit()]).toEqual([
      '2,50/с', '1,2/мин', '1,8/ч', '1/д', '/мин',
    ])
    document.documentElement.lang = 'en'
    expect([formatRate(0.02), perMinuteUnit()]).toEqual(['1.2/min', '/min'])
  })
})

describe('the decimal mark of the reader language', () => {
  afterEach(() => {
    document.documentElement.lang = ''
  })

  it('writes a comma in Uzbek and Russian on every unit', () => {
    for (const lang of ['uz', 'ru']) {
      document.documentElement.lang = lang
      expect(formatDurationNs(42_709_400)).toBe('42,7 ms')
      expect(formatBytes(1.67 * 1024 ** 3)).toBe('1,67 GiB')
      expect(formatPercent(0.046)).toBe('4,6%')
      expect(formatPercent(0.00001)).toBe('<0,01%')
      expect(formatRate(2.5).startsWith('2,50/')).toBe(true)
      expect(formatRate(0.02).startsWith('1,2/')).toBe(true)
      expect(formatCount(12_300)).toBe('12,3k')
    }
  })

  it('keeps the point in English and leaves whole numbers alone', () => {
    document.documentElement.lang = 'en'
    expect(formatDurationNs(42_709_400)).toBe('42.7 ms')
    expect(formatBytes(1.67 * 1024 ** 3)).toBe('1.67 GiB')
    document.documentElement.lang = 'uz'
    expect(formatDurationNs(340e6)).toBe('340 ms')
    expect(formatCount(950)).toBe('950')
  })
})

describe('formatDecimal', () => {
  afterEach(() => {
    document.documentElement.lang = ''
  })

  it('is toFixed with the reader’s decimal mark', () => {
    expect(formatDecimal(0.987, 2)).toBe('0.99')
    document.documentElement.lang = 'uz'
    expect(formatDecimal(0.987, 2)).toBe('0,99')
    expect(formatDecimal(-4.56, 1)).toBe('-4,6')
    expect(formatDecimal(12, 0)).toBe('12')
  })
})

describe('formatSpan', () => {
  afterEach(() => {
    document.documentElement.lang = ''
  })

  it('says a length of time in two units at most', () => {
    expect(formatSpan(42)).toBe('42s')
    expect(formatSpan(90)).toBe('1m 30s')
    expect(formatSpan(3599.6)).toBe('1h')
    expect(formatSpan(3 * 3600 + 30 * 60 + 20)).toBe('3h 30m')
    expect(formatSpan(86_400 - 10)).toBe('1d')
    expect(formatSpan(2 * 86_400 + 4 * 3600)).toBe('2d 4h')
    expect(formatSpan(-5)).toBe('0s')
  })

  it('uses the reader’s words, not English letters (an Uzbek page read "10m" as metres)', () => {
    document.documentElement.lang = 'uz'
    expect(formatSpan(600)).toBe('10 daqiqa')
    expect(formatSpan(3 * 3600 + 15 * 60)).toBe('3 soat 15 daqiqa')
    expect(formatSpan(2 * 86_400)).toBe('2 kun')
    expect(formatDurationNs(90 * 1e9)).toBe('1 daqiqa 30 soniya')
    document.documentElement.lang = 'ru'
    expect(formatSpan(90)).toBe('1 мин 30 с')
    expect(formatSpan(26 * 3600)).toBe('1 д 2 ч')
  })
})

describe('formatDay', () => {
  afterEach(() => {
    document.documentElement.lang = ''
  })

  // Chrome has no Uzbek date data, and the machine's locale wrote "Nov 26"
  // on an Uzbek page's chart axis.
  it('names the month in the page language, not the machine’s', () => {
    const thursday = new Date(2026, 10, 26, 0, 13)
    expect(formatDay(thursday)).toBe('Nov 26')
    document.documentElement.lang = 'uz'
    expect(formatDay(thursday)).toBe('26-noy')
    expect(formatDay(thursday, true)).toBe('Pay, 26-noy')
    expect(formatDay(new Date(2026, 0, 4), true)).toBe('Yak, 4-yan')
    document.documentElement.lang = 'ru'
    expect(formatDay(thursday)).toMatch(/^26 нояб/)
  })
})

describe('formatMetricReading', () => {
  it('scales bytes to the unit a person reads', () => {
    expect(formatMetricReading(512, 'By')).toBe('512 B')
    expect(formatMetricReading(4 * 1024 * 1024 * 1024, 'By')).toBe('4.0 GiB')
  })

  it('shows sub-second durations in milliseconds', () => {
    expect(formatMetricReading(0.0032, 's')).toBe('3.2 ms')
    expect(formatMetricReading(2.5, 's')).toBe('2.50 s')
  })

  it('leaves a unit it does not understand alone', () => {
    // Inventing a conversion for an unknown unit would be worse than the raw
    // number: the reader can at least check the raw one against the exporter.
    expect(formatMetricReading(0.42, 'ratio')).toBe('0.42')
    expect(formatMetricReading(1500, '{requests}')).toBe('1500')
  })

  // prod edgeproof-robot: the threads axis read "15,00" and the CPU axis
  // "0,015" beside a table that said "0,84%".
  it('drops trailing zeros and says a utilization as a share', () => {
    expect(formatMetricReading(15, '{thread}')).toBe('15')
    expect(formatMetricReading(11.25, '{thread}')).toBe('11.25')
    expect(formatMetricReading(0.0084, '1', 'process.cpu.utilization')).toBe('0.84%')
    expect(formatMetricReading(0.0084, '1', 'process.cpu.time')).toBe('0.0084')
  })

  it('renders a value that is not a number as an em dash', () => {
    expect(formatMetricReading(Number.NaN, '')).toBe('—')
  })
})
