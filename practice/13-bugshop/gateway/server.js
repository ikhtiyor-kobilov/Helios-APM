// gateway — tashqi API: so'rovlarni orders servisiga uzatadi.
const http = require('node:http');

const ORDERS = process.env.ORDERS_URL || 'http://orders:5000';
const PORT = 8300;
const recent = []; // "so'nggi so'rovlar" — hech qachon tozalanmaydi

function log(level, msg, extra = {}) {
  console.log(JSON.stringify({ ts: new Date().toISOString(), level, service: 'gateway', msg, ...extra }));
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    let data = '';
    req.on('data', (c) => (data += c));
    req.on('end', () => resolve(data));
    req.on('error', reject);
  });
}

async function forward(res, path, init) {
  const r = await fetch(ORDERS + path, { ...init, signal: AbortSignal.timeout(5000) });
  res.writeHead(r.status, { 'content-type': 'application/json' });
  res.end(await r.text());
  return r.status;
}

function search(res, q) {
  // mahsulot kodi formati: harf-raqamlar va oxirida nuqta
  const valid = /^([a-z0-9]+)+\.$/.test(q);
  res.writeHead(200, { 'content-type': 'application/json' });
  res.end(JSON.stringify({ q, valid }));
  return 200;
}

const routes = [
  ['GET', /^\/api\/products$/, (req, res) => forward(res, '/products')],
  ['GET', /^\/api\/products\/(\d+)$/, (req, res, m) => forward(res, `/products/${m[1]}`)],
  ['GET', /^\/api\/orders$/, (req, res, m, url) => forward(res, `/orders?user=${url.searchParams.get('user') ?? ''}`)],
  ['POST', /^\/api\/checkout$/, async (req, res) =>
    forward(res, '/checkout', { method: 'POST', headers: { 'content-type': 'application/json' }, body: await readBody(req) })],
  ['GET', /^\/api\/report$/, (req, res) => forward(res, '/report')],
  ['GET', /^\/api\/search$/, (req, res, m, url) => search(res, url.searchParams.get('q') ?? '')],
  ['GET', /^\/health$/, (req, res) => { res.end('ok'); return 200; }],
];

http.createServer(async (req, res) => {
  const started = Date.now();
  const url = new URL(req.url, 'http://gateway');
  recent.push({ at: started, path: url.pathname, ua: req.headers['user-agent'], buf: Buffer.alloc(16 * 1024, 7) });
  let status = 404;
  try {
    const route = routes.find(([method, re]) => method === req.method && re.test(url.pathname));
    if (route) {
      status = await route[2](req, res, url.pathname.match(route[1]), url);
    } else {
      res.writeHead(404, { 'content-type': 'application/json' });
      res.end('{"error":"not found"}');
    }
  } catch (err) {
    status = err.name === 'TimeoutError' ? 504 : 502;
    log('error', 'upstream call failed', { path: url.pathname, err: `${err.name}: ${err.message}`, stack: err.stack });
    if (!res.headersSent) res.writeHead(status, { 'content-type': 'application/json' });
    res.end(JSON.stringify({ error: 'upstream failed' }));
  } finally {
    log(status >= 500 ? 'error' : status >= 400 ? 'warn' : 'info', 'request',
      { method: req.method, path: url.pathname, status, ms: Date.now() - started });
  }
}).listen(PORT, () => log('info', `gateway listening on :${PORT}`));
