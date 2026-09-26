/*
 * HELIOS real-user monitoring.
 *
 * One script tag, no dependencies, no build step:
 *
 *   <script src="https://helios.example.com/rum.js" defer
 *           data-endpoint="https://helios.example.com:4318"
 *           data-service="shop-web" data-env="production" data-version="1.4.2"></script>
 *
 * What it sends, as OTLP/JSON spans to data-endpoint + "/v1/traces":
 *
 *   - one "page view" server span per page, whose duration is the load time and
 *     whose attributes carry the Core Web Vitals (LCP, INP, CLS) and FCP/TTFB.
 *     It is marked failed when a script error happened on that page, so the
 *     service's error rate reads as "pages where something broke".
 *   - one span per uncaught error or unhandled rejection, with an exception
 *     event, so the errors page groups them like any backend exception.
 *   - one client span per fetch(), carrying a W3C traceparent to the origins it
 *     is allowed to (same origin, plus data-propagate), so a slow click is one
 *     trace from the browser into the backend.
 *
 * Optional: data-key (an ingest key; a browser key is public by nature, so give
 * it the ingest scope and nothing else), data-sample (0..1 of sessions),
 * data-propagate (comma-separated origins that accept a traceparent header).
 */
;(function () {
  'use strict'

  var script = document.currentScript
  if (!script || window.__heliosRum) return
  var cfg = script.dataset || {}
  var endpoint = (cfg.endpoint || '').replace(/\/+$/, '')
  if (!endpoint || !window.fetch || !window.crypto || !crypto.getRandomValues) return

  var sample = cfg.sample === undefined ? 1 : Number(cfg.sample)
  var session = sessionId()
  if (!(sampled(session) < sample)) return
  window.__heliosRum = true

  var service = cfg.service || location.hostname || 'web'
  var nativeFetch = window.fetch.bind(window)
  var queue = []
  var view = null
  var propagate = [location.origin].concat(
    (cfg.propagate || '')
      .split(',')
      .map(function (s) {
        return s.trim().replace(/\/+$/, '')
      })
      .filter(Boolean),
  )

  /* --- identifiers and time ------------------------------------------------ */

  function hex(bytes) {
    var a = new Uint8Array(bytes)
    crypto.getRandomValues(a)
    var out = ''
    for (var i = 0; i < a.length; i++) out += (a[i] < 16 ? '0' : '') + a[i].toString(16)
    return out
  }

  function sessionId() {
    try {
      var id = sessionStorage.getItem('helios.rum.session')
      if (!id) {
        id = hex(8)
        sessionStorage.setItem('helios.rum.session', id)
      }
      return id
    } catch (e) {
      return hex(8)
    }
  }

  // A session is in or out as a whole, so a sampled session is a complete one.
  function sampled(id) {
    return parseInt(id.slice(0, 8), 16) / 0xffffffff
  }

  var origin = performance.timeOrigin || Date.now() - performance.now()
  function nanos(perfMs) {
    return String(Math.round((origin + perfMs) * 1e6))
  }

  /* --- what a page is ------------------------------------------------------- */

  // /orders/8412 and /orders/8413 are one page seen twice. Numbers, UUIDs and
  // long hex runs are the ids that make every URL unique.
  function pageOf(path) {
    return (
      path
        .split('/')
        .map(function (seg) {
          if (/^\d+$/.test(seg)) return ':id'
          if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(seg)) return ':id'
          if (/^[0-9a-f]{16,}$/i.test(seg)) return ':id'
          return seg
        })
        .join('/') || '/'
    )
  }

  function browser() {
    var ua = navigator.userAgent
    var name = /Edg\//.test(ua)
      ? 'Edge'
      : /OPR\//.test(ua)
        ? 'Opera'
        : /Firefox\//.test(ua)
          ? 'Firefox'
          : /Chrome\//.test(ua)
            ? 'Chrome'
            : /Safari\//.test(ua)
              ? 'Safari'
              : 'Other'
    return { name: name, mobile: /Mobi|Android/i.test(ua) ? 'true' : 'false' }
  }

  function strip(url) {
    try {
      var u = new URL(url, location.href)
      return u.origin + u.pathname
    } catch (e) {
      return String(url).split('?')[0]
    }
  }

  /* --- spans ---------------------------------------------------------------- */

  function attrs(obj) {
    var out = []
    for (var k in obj) {
      if (obj[k] === undefined || obj[k] === null || obj[k] === '') continue
      out.push({ key: k, value: { stringValue: String(obj[k]) } })
    }
    return out
  }

  function startView(soft) {
    var b = browser()
    view = {
      traceId: hex(16),
      spanId: hex(8),
      start: soft ? performance.now() : 0,
      end: null,
      soft: soft,
      page: pageOf(location.pathname),
      url: location.origin + location.pathname,
      vitals: {},
      error: null,
      browser: b,
      sent: false,
    }
  }

  function viewSpan(v) {
    var end = v.end !== null ? v.end : performance.now()
    var a = {
      'http.url': v.url,
      'rum.page': v.page,
      'rum.session': session,
      'rum.navigation': v.soft ? 'soft' : 'load',
      'browser.name': v.browser.name,
      'browser.mobile': v.browser.mobile,
    }
    for (var k in v.vitals) a['webvitals.' + k] = Math.round(v.vitals[k] * 1000) / 1000
    return {
      traceId: v.traceId,
      spanId: v.spanId,
      name: v.page,
      kind: 2,
      startTimeUnixNano: nanos(v.start),
      endTimeUnixNano: nanos(Math.max(end, v.start)),
      attributes: attrs(a),
      status: v.error ? { code: 2, message: v.error } : { code: 1 },
    }
  }

  function finishView() {
    if (!view || view.sent) return
    view.sent = true
    queue.push(viewSpan(view))
  }

  function errorSpan(type, message, stack) {
    var now = performance.now()
    if (view && !view.error) view.error = type + ': ' + message
    queue.push({
      traceId: view ? view.traceId : hex(16),
      spanId: hex(8),
      parentSpanId: view ? view.spanId : undefined,
      name: 'script error',
      kind: 1,
      startTimeUnixNano: nanos(now),
      endTimeUnixNano: nanos(now),
      attributes: attrs({ 'rum.page': view ? view.page : pageOf(location.pathname), 'rum.session': session }),
      status: { code: 2, message: message },
      events: [
        {
          name: 'exception',
          timeUnixNano: nanos(now),
          attributes: attrs({
            'exception.type': type,
            'exception.message': message,
            'exception.stacktrace': stack ? String(stack).slice(0, 4000) : undefined,
          }),
        },
      ],
    })
  }

  /* --- sending -------------------------------------------------------------- */

  function flush() {
    if (queue.length === 0) return
    var spans = queue.splice(0, queue.length)
    var body = JSON.stringify({
      resourceSpans: [
        {
          resource: {
            attributes: attrs({
              'service.name': service,
              'service.version': cfg.version,
              'deployment.environment': cfg.env,
              'telemetry.sdk.name': 'helios-rum',
              'telemetry.sdk.language': 'webjs',
              'helios.rum': 'true',
            }),
          },
          scopeSpans: [{ scope: { name: 'helios.rum', version: '1' }, spans: spans }],
        },
      ],
    })
    var headers = { 'Content-Type': 'application/json' }
    if (cfg.key) headers['X-Helios-Api-Key'] = cfg.key
    try {
      // keepalive lets the request outlive the page it was sent from, which
      // is when the page view is finally complete.
      nativeFetch(endpoint + '/v1/traces', {
        method: 'POST',
        headers: headers,
        body: body,
        keepalive: body.length < 60000,
        credentials: 'omit',
      }).catch(function () {})
    } catch (e) {
      /* a monitoring script must never be the thing that breaks the page */
    }
  }

  /* --- Web Vitals ----------------------------------------------------------- */

  function observe(type, cb, opts) {
    try {
      var po = new PerformanceObserver(function (list) {
        list.getEntries().forEach(cb)
      })
      po.observe(Object.assign({ type: type, buffered: true }, opts || {}))
    } catch (e) {
      /* unsupported in this browser: that vital is simply absent */
    }
  }

  function vital(name, value) {
    if (view && !view.soft) view.vitals[name] = value
  }

  observe('largest-contentful-paint', function (e) {
    vital('lcp', e.startTime)
  })
  observe('paint', function (e) {
    if (e.name === 'first-contentful-paint') vital('fcp', e.startTime)
  })
  var cls = 0
  observe('layout-shift', function (e) {
    if (!e.hadRecentInput) {
      cls += e.value
      vital('cls', cls)
    }
  })
  var inp = 0
  observe(
    'event',
    function (e) {
      if (e.interactionId && e.duration > inp) {
        inp = e.duration
        if (view) view.vitals.inp = inp
      }
    },
    { durationThreshold: 40 },
  )

  function navigationTiming() {
    var nav = performance.getEntriesByType && performance.getEntriesByType('navigation')[0]
    if (!nav || !view) return
    vital('ttfb', nav.responseStart)
    if (nav.loadEventEnd > 0) view.end = nav.loadEventEnd
  }

  /* --- errors --------------------------------------------------------------- */

  window.addEventListener('error', function (event) {
    // A resource that failed to load reports here too, with no message.
    if (!event.message) return
    var err = event.error || {}
    errorSpan(err.name || 'Error', event.message, err.stack)
  })
  window.addEventListener('unhandledrejection', function (event) {
    var reason = event.reason || {}
    errorSpan(
      reason.name || 'UnhandledRejection',
      reason.message || String(event.reason),
      reason.stack,
    )
  })

  /* --- fetch ---------------------------------------------------------------- */

  function mayPropagate(url) {
    try {
      var o = new URL(url, location.href).origin
      return propagate.indexOf(o) >= 0
    } catch (e) {
      return false
    }
  }

  window.fetch = function (input, init) {
    var url = typeof input === 'string' ? input : input && input.url ? input.url : String(input)
    if (url.indexOf(endpoint) === 0) return nativeFetch(input, init)

    var traceId = view ? view.traceId : hex(16)
    var spanId = hex(8)
    var start = performance.now()
    var method = ((init && init.method) || (input && input.method) || 'GET').toUpperCase()

    if (mayPropagate(url)) {
      init = Object.assign({}, init)
      var h = new Headers((init && init.headers) || (input && input.headers) || {})
      h.set('traceparent', '00-' + traceId + '-' + spanId + '-01')
      init.headers = h
    }

    function record(status, error) {
      var end = performance.now()
      queue.push({
        traceId: traceId,
        spanId: spanId,
        parentSpanId: view ? view.spanId : undefined,
        name: method + ' ' + pageOf(new URL(url, location.href).pathname),
        kind: 3,
        startTimeUnixNano: nanos(start),
        endTimeUnixNano: nanos(end),
        attributes: attrs({
          'http.method': method,
          'http.url': strip(url),
          'http.status_code': status || undefined,
          'rum.page': view ? view.page : undefined,
          'rum.session': session,
        }),
        status: error || status >= 400 ? { code: 2, message: error || 'HTTP ' + status } : { code: 0 },
      })
    }

    return nativeFetch(input, init).then(
      function (resp) {
        record(resp.status)
        return resp
      },
      function (err) {
        record(0, (err && err.message) || 'network error')
        throw err
      },
    )
  }

  /* --- single-page navigation ----------------------------------------------- */

  function softNavigate() {
    if (view && pageOf(location.pathname) === view.page) return
    finishView()
    startView(true)
    // A soft navigation has no load event. Two frames after the route change
    // is when the new screen has been painted, which is what a person waits
    // for.
    requestAnimationFrame(function () {
      requestAnimationFrame(function () {
        if (view && view.soft && view.end === null) view.end = performance.now()
      })
    })
  }

  ;['pushState', 'replaceState'].forEach(function (fn) {
    var original = history[fn]
    history[fn] = function () {
      var result = original.apply(this, arguments)
      softNavigate()
      return result
    }
  })
  window.addEventListener('popstate', softNavigate)

  /* --- lifecycle ------------------------------------------------------------ */

  startView(false)
  if (document.readyState === 'complete') navigationTiming()
  else
    window.addEventListener('load', function () {
      setTimeout(navigationTiming, 0)
    })

  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'hidden') {
      finishView()
      flush()
    }
  })
  window.addEventListener('pagehide', function () {
    finishView()
    flush()
  })
  setInterval(flush, 10000)

  // For tests and for a page that wants to send before it navigates away.
  window.__heliosRumFlush = function () {
    finishView()
    flush()
  }
})()
