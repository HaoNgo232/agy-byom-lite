import { readFileSync } from 'node:fs';
import { SidecarApp, Response } from 'sidecar_sdk';

const GATEWAY = (process.env.AGY_BYOM_URL || 'http://127.0.0.1:24180').replace(/\/+$/, '');

async function proxyGateway(path, opts = {}, timeoutMs = 20000) {
  try {
    const res = await fetch(`${GATEWAY}${path}`, {
      ...opts,
      headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) },
      signal: AbortSignal.timeout(timeoutMs),
    });
    const text = await res.text();
    let data;
    try {
      data = JSON.parse(text);
    } catch {
      data = { raw: text };
    }
    return new Response(JSON.stringify(data), {
      status: res.status,
      contentType: 'application/json; charset=utf-8',
    });
  } catch (err) {
    return new Response(JSON.stringify({ offline: true, error: String(err?.message || err) }), {
      status: 503,
      contentType: 'application/json; charset=utf-8',
    });
  }
}

const HTML = readFileSync(new URL('./ui.html', import.meta.url), 'utf8');

const app = new SidecarApp();

app.page('/', () => new Response(HTML, { contentType: 'text/html; charset=utf-8' }));

app.api('/api/overview', () => proxyGateway('/api/v1/overview'), 'GET');
app.api('/api/config', () => proxyGateway('/api/v1/config'), 'GET');
app.api('/api/config', (data) => proxyGateway('/api/v1/config?sync=1', { method: 'PUT', body: JSON.stringify(data || {}) }), 'PUT');
app.api('/api/test', (data) => proxyGateway('/api/v1/providers/test', {
  method: 'POST',
  body: JSON.stringify(data || {}),
}, 50000), 'POST');
app.api('/api/models', (data) => proxyGateway('/api/v1/providers/models', {
  method: 'POST',
  body: JSON.stringify(data || {}),
}), 'POST');
app.api('/api/antigravity/sync', (data) => proxyGateway('/api/v1/antigravity/sync', { method: 'POST', body: JSON.stringify(data || {}) }), 'POST');
app.api('/api/antigravity/status', () => proxyGateway('/api/v1/antigravity/status'), 'GET');
app.api('/api/antigravity/restart', () => proxyGateway('/api/v1/antigravity/restart', { method: 'POST', body: '{}' }, 30000), 'POST');
app.api('/api/metrics/reset', () => proxyGateway('/api/v1/metrics/reset', { method: 'POST', body: '{}' }), 'POST');
app.api('/api/breaker/reset', () => proxyGateway('/api/v1/breaker/reset', { method: 'POST', body: '{}' }), 'POST');

app.run();
