// HIG audit capture (evidence branch only, never merged). Runs against a running API + Vite dev server.
// PASS=empty (fresh database) or PASS=full (hospital simulation). Output: $OUT/<pass>/<state>/<width>-<scheme>/<route>.png
// plus $OUT/<pass>/report.json with automated measurements.
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { chromium } from '../../frontend/node_modules/playwright/index.mjs';

const base = process.env.BASE_URL ?? 'http://127.0.0.1:5173';
const pass = process.env.PASS ?? 'full';
const out = `${process.env.OUT ?? 'hig-shots'}/${pass}`;
const axeSource = await readFile(process.env.AXE_PATH, 'utf8');

const routesSource = await readFile('frontend/src/app/routes.ts', 'utf8');
const routes = [...routesSource.matchAll(/id: '(\w+)',\s*pattern: '([^']+)'/g)].map((m) => ({
  id: m[1],
  pattern: m[2],
}));

const widths = { 390: { width: 390, height: 844 }, 820: { width: 820, height: 1180 }, 1280: { width: 1280, height: 800 } };
const report = { routes: routes.length, shots: [], ids: {}, notes: [] };
const browser = await chromium.launch();

async function newContext(width, scheme, storageState) {
  return browser.newContext({
    viewport: widths[width],
    hasTouch: width < 1000,
    isMobile: width < 500,
    colorScheme: scheme,
    locale: 'de-DE',
    reducedMotion: 'reduce',
    storageState,
    baseURL: base,
  });
}

async function settle(page) {
  await page.waitForLoadState('networkidle', { timeout: 10000 }).catch(() => {});
  await page
    .waitForFunction(() => !document.querySelector('[class*="skeleton" i], [aria-busy="true"]'), null, { timeout: 6000 })
    .catch(() => {});
  await page.waitForTimeout(250);
}

async function login(user, password) {
  const ctx = await newContext(1280, 'light');
  const page = await ctx.newPage();
  await page.goto('/');
  await settle(page);
  const inputs = page.locator('input');
  await inputs.nth(0).fill(user);
  await inputs.nth(1).fill(password);
  await page.locator('button[type=submit]').click();
  await settle(page);
  const state = await ctx.storageState();
  await ctx.close();
  return state;
}

function measure() {
  const visible = (el) => {
    const r = el.getBoundingClientRect();
    const s = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none' && r.right > 0;
  };
  const label = (el) =>
    (el.getAttribute('aria-label') || el.innerText || el.getAttribute('title') || el.getAttribute('name') || el.tagName)
      .trim()
      .replace(/\s+/g, ' ')
      .slice(0, 50);
  const small = [];
  const targets = [];
  const min = window.innerWidth >= 1000 ? 20 : 28;
  for (const el of document.querySelectorAll('body *')) {
    if (!visible(el)) continue;
    const own = [...el.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim());
    const size = parseFloat(getComputedStyle(el).fontSize);
    if (own && size < 11 && el.getBoundingClientRect().width > 2) small.push(`${size}px ${label(el)}`);
    if (el.matches('button, a[href], input, select, textarea, summary, [role=button], [role=tab]')) {
      const host = el.matches('input[type=checkbox], input[type=radio]') ? el.closest('label') || el : el;
      const r = host.getBoundingClientRect();
      const inline = el.tagName === 'A' && getComputedStyle(el).display === 'inline';
      if (!inline && r.width > 2 && (r.height < min || r.width < min))
        targets.push(`${Math.round(r.width)}x${Math.round(r.height)} ${label(el)}`);
    }
  }
  const main = document.querySelector('main') || document.body;
  const text = main.innerText;
  const raw = [
    ...new Set(
      text.match(
        /\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b|\b\d{4}-\d\d-\d\dT\d\d:\d\d\S*|\b[a-z]+(?:_[a-z]+)+\b|\b[a-z]+\.[a-z]+[._][a-z_.]+\b|\bundefined\b|\bNaN\b|\[object Object\]/g,
      ) || [],
    ),
  ].slice(0, 15);
  const wide = [];
  const doc = document.documentElement;
  if (doc.scrollWidth > doc.clientWidth + 1 || window.innerWidth > screen.width + 1) {
    for (const el of main.querySelectorAll('*')) {
      if (el.getBoundingClientRect().right > screen.width + 1 && wide.length < 5) wide.push(`${el.tagName}.${el.className} ${label(el)}`);
    }
  }
  return {
    title: document.title,
    h1: [...document.querySelectorAll('h1')].map((h) => h.innerText.trim()),
    overflowX: Math.max(doc.scrollWidth, window.innerWidth) - screen.width,
    wide,
    small: [...new Set(small)].slice(0, 10),
    targets: [...new Set(targets)].slice(0, 15),
    raw,
    controls: main.querySelectorAll('button, input, select, textarea, [role=tab]').length,
    height: doc.scrollHeight,
    textStart: text.replace(/\s+/g, ' ').slice(0, 300),
  };
}

async function shoot(page, state, width, scheme, name, { axe = false } = {}) {
  const dir = `${out}/${state}/${width}-${scheme}`;
  await mkdir(dir, { recursive: true });
  const entry = { state, width, scheme, name, url: new URL(page.url()).pathname };
  try {
    Object.assign(entry, await page.evaluate(measure));
    if (axe) {
      await page.addScriptTag({ content: axeSource });
      entry.axe = await page.evaluate(async () => {
        const result = await window.axe.run(document, { resultTypes: ['violations'] });
        return result.violations.map((v) => ({
          id: v.id,
          impact: v.impact,
          count: v.nodes.length,
          sample: v.nodes.slice(0, 3).map((n) => `${n.target.join(' ')} :: ${n.any[0]?.message ?? ''}`.slice(0, 220)),
        }));
      });
    }
    // Cap very long pages so the images stay readable.
    const height = Math.min(entry.height, 2600);
    await page.setViewportSize({ width: widths[width].width, height: Math.max(height, widths[width].height) });
    await page.screenshot({ path: `${dir}/${name}.png` });
    await page.setViewportSize(widths[width]);
  } catch (error) {
    entry.failed = String(error).slice(0, 300);
  }
  report.shots.push(entry);
}

async function collectIds(page) {
  const hrefs = await page.locator('a[href^="/"]').evaluateAll((a) => a.map((x) => x.getAttribute('href').split('?')[0]));
  for (const route of routes.filter((r) => r.pattern.includes(':'))) {
    if (report.ids[route.id]) continue;
    const re = new RegExp(`^${route.pattern.replace(':id', '[0-9a-f-]{36}')}$`);
    const hit = hrefs.find((h) => re.test(h));
    if (hit) report.ids[route.id] = hit;
  }
}

async function visit(page, path) {
  await page.goto(path);
  await settle(page);
}

const password = pass === 'full' ? 'turaco-sim-password' : null;
const admin = await login('devadmin', 'turaco-dev-password');

// Modules that are off by default: capture the "switched off" view once, then enable them.
{
  const ctx = await newContext(1280, 'light', admin);
  const page = await ctx.newPage();
  await visit(page, '/presence');
  await shoot(page, 'disabled', 1280, 'light', 'presence-module-off');
  await page.evaluate(() => (window.__reason = 'initial_setup'));
  const results = await page.evaluate(async () => {
    const list = await (await fetch('/api/v1/admin/modules')).json();
    const out = [];
    for (const m of list.items.filter((x) => !x.switchOn)) {
      const res = await fetch(`/api/v1/admin/modules/${m.key}/enable`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ expectedVersion: m.version, reasonCode: window.__reason }),
      });
      out.push(`${m.key}: ${res.status} ${res.ok ? '' : await res.text()}`);
    }
    return out;
  });
  report.notes.push(...results);
  await ctx.close();
}

const statics = routes.filter((r) => !r.pattern.includes(':'));
const details = routes.filter((r) => r.pattern.includes(':'));

async function matrix(state, user, list, combos, options = {}) {
  for (const [width, scheme] of combos) {
    const ctx = await newContext(width, scheme, user);
    const page = await ctx.newPage();
    if (options.intercept) await options.intercept(page);
    for (const route of list) {
      const path = route.pattern.includes(':') ? report.ids[route.id] : route.pattern;
      if (!path) continue;
      if (options.intercept) {
        await page.goto(path).catch(() => {});
        await page.waitForTimeout(options.wait);
      } else {
        await visit(page, path);
        if (pass === 'full') await collectIds(page);
      }
      await shoot(page, state, width, scheme, route.id, { axe: options.axe && width !== 820 });
    }
    await ctx.close();
  }
}

const all = [[1280, 'light'], [390, 'light'], [820, 'light'], [1280, 'dark'], [390, 'dark'], [820, 'dark']];

const shard = process.env.SHARD ?? 'desktop';
const combos = { desktop: [all[0], all[3]], mobile: [all[1], all[4]], tablet: [all[2], all[5]] };

async function discover() {
  const ctx = await newContext(1280, 'light', admin);
  const page = await ctx.newPage();
  for (const route of statics) {
    await visit(page, route.pattern);
    await collectIds(page);
  }
  const lists = {
    requestDetail: '/requests', approvalDetail: '/approvals', deviceDetail: '/devices', remoteAccessSessionDetail: '/remote-access/sessions',
    managementArtifactDetail: '/management-artifacts', softwareVersionDetail: '/software/versions', deploymentDetail: '/deployments',
    targetSetDetail: '/target-sets', orderDetail: '/procurement/orders', securityAdvisoryDetail: '/security/advisories',
    securityFindingDetail: '/security/findings', initiativeDetail: '/initiatives', infrastructureRack: '/infrastructure/racks',
    runbookDetail: '/runbooks', runbookEdit: '/runbooks', recurrenceDetail: '/recurring-tasks', externalPartyDetail: '/external-parties',
    directorySyncRun: '/directory/sync-runs', taskBoard: '/task-boards', deviceManagementDiff: '/devices',
    endpointGroupManagement: '/directory-groups', groupManagementDiff: '/directory-groups', endpointUserManagement: '/users',
  };
  for (const [id, path] of Object.entries(lists)) {
    if (report.ids[id]) continue;
    const first = await page.evaluate(async (p) => {
      const res = await fetch(`/api/v1${p}`);
      return res.ok ? (await res.json()).items?.[0]?.id : `status ${res.status}`;
    }, path);
    if (/^[0-9a-f-]{36}$/.test(first ?? '')) report.ids[id] = routes.find((r) => r.id === id).pattern.replace(':id', first);
    else report.notes.push(`no record for ${id}: ${first}`);
  }
  // Detail pages link to further detail pages: follow them once.
  for (const path of Object.values(report.ids)) {
    await visit(page, path);
    await collectIds(page);
  }
  await ctx.close();
}

if (pass === 'empty') {
  await matrix('empty', admin, statics, [[1280, 'light'], [390, 'light'], [1280, 'dark'], [390, 'dark']]);
} else if (combos[shard]) {
  await discover();
  await matrix('full', admin, [...statics, ...details], combos[shard], { axe: true });
} else {
  await discover();
  const reads = /\/api\/v1\/(?!auth\/|modules\/status|ai\/status|presence\/status)/;
  const failing = (page) =>
    page.route(reads, (route) =>
      route.request().method() === 'GET'
        ? route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":{"code":"platform.internal","message":"internal error"}}' })
        : route.continue(),
    );
  const hanging = (page) => page.route(reads, () => {});
  await matrix('error', admin, [...statics, ...details], [[390, 'light'], [1280, 'dark']], { intercept: failing, wait: 1200 });
  await matrix('loading', admin, [...statics, ...details], [[390, 'light']], { intercept: hanging, wait: 700 });

  const employee = await login('katharina.brandt', password);
  const own = statics.filter((r) => ['home', 'me', 'myTickets', 'ticketNew', 'catalog', 'requests', 'myAssets', 'knowledge', 'notifications', 'approvals', 'users', 'audit', 'assets'].includes(r.id));
  await matrix('employee', employee, own, [[390, 'light'], [390, 'dark'], [1280, 'light']], { axe: false });

  // Signed out, login, navigation menu, keyboard focus, validation errors and 200 % zoom equivalent.
  for (const [width, scheme] of all) {
    const ctx = await newContext(width, scheme);
    const page = await ctx.newPage();
    await visit(page, '/');
    await shoot(page, 'auth', width, scheme, 'login', { axe: width !== 820 });
    await page.locator('input').nth(0).fill('devadmin');
    await page.locator('input').nth(1).fill('wrong password');
    await page.locator('button[type=submit]').click();
    await page.waitForTimeout(900);
    await shoot(page, 'auth', width, scheme, 'login-wrong');
    await ctx.close();
  }
  for (const [width, scheme] of all) {
    const ctx = await newContext(width, scheme, admin);
    const page = await ctx.newPage();
    await visit(page, '/');
    const menu = page.locator('header button[aria-expanded]').first();
    if (await menu.isVisible().catch(() => false)) {
      await menu.click();
      await page.waitForTimeout(500);
      await shoot(page, 'interaction', width, scheme, 'menu-open');
    }
    await visit(page, '/service-desk');
    for (let i = 0; i < 6; i++) await page.keyboard.press('Tab');
    await shoot(page, 'interaction', width, scheme, 'keyboard-focus');
    for (const [name, path] of [['submit-ticket', '/support/new'], ['submit-task', '/tasks/new'], ['submit-change', '/changes/new'], ['submit-user', '/admin/users/new'], ['submit-asset', '/assets/new']]) {
      await visit(page, path);
      await page.locator('main button[type=submit]').first().click({ timeout: 2000 }).catch(() => {});
      await page.waitForTimeout(600);
      await shoot(page, 'interaction', width, scheme, name);
    }
    await ctx.close();
  }
  {
    // 640 CSS px at 1280 equals 200 % browser zoom.
    widths[640] = { width: 640, height: 400 };
    await matrix('zoom200', admin, statics, [[640, 'light']]);
  }
}

await mkdir(out, { recursive: true });
await writeFile(`${out}/report.json`, JSON.stringify(report));
console.log(pass, 'shots', report.shots.length, 'failed', report.shots.filter((s) => s.failed).length, report.notes);
await browser.close();
