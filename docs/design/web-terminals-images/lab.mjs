// node lab.mjs: drives /lab/terminals in headless Chromium, per library and renderer, and prints JSON results.
import puppeteer from 'puppeteer-core';
const exe = process.env.CHROME;
const out = [];
const browser = await puppeteer.launch({ executablePath: exe, headless: true, args: ['--no-sandbox', '--enable-unsafe-swiftshader', '--use-angle=swiftshader'] });
const cases = [['ghostty-web', null], ['xterm.js', 'webgl'], ['xterm.js', 'dom'], ['wterm', 'dom'], ['wterm', 'webgl']];
for (const [lib, renderer] of cases) {
  const page = await browser.newPage();
  await page.setViewport({ width: 1280, height: 900 });
  const logs = [];
  page.on('console', (m) => { if (m.type() === 'error' || m.type() === 'warn') logs.push(m.text().slice(0, 160)); });
  page.on('pageerror', (e) => logs.push('pageerror ' + String(e).slice(0, 160)));
  await page.evaluateOnNewDocument(() => { window.__csp = []; document.addEventListener('securitypolicyviolation', (e) => window.__csp.push(`${e.violatedDirective} ${e.blockedURI} ${String(e.sample).slice(0, 50)}`)); });
  await page.goto('http://localhost:4173/lab/terminals', { waitUntil: 'networkidle0' });
  const tabs = await page.$$('[role=tab]');
  for (const t of tabs) if ((await t.evaluate((e) => e.textContent)).includes(lib)) await t.click();
  if (renderer) { const sel = await page.$('select'); if (sel) await page.select('select', renderer); }
  const status = () => page.$eval('p.status', (e) => e.textContent.replace(/\s+/g, ' ').trim());
  const errorText = () => page.$$eval('p.error', (es) => es.map((e) => e.textContent.trim()).join(' | '));
  try { await page.waitForFunction(() => /renderer/.test(document.querySelector('p.status')?.textContent ?? ''), { timeout: 20000 }); } catch {}
  await new Promise((r) => setTimeout(r, 800));
  const r = { lib, renderer, mounted: await status(), error: await errorText() };
  const slug = `${lib.replace(/\W/g, '')}-${renderer ?? 'canvas'}`;
  await page.screenshot({ path: `/workspace/screenshots/lab/${slug}.png` });
  // Typing through the library's own input path.
  await page.click('[data-testid=terminal-host]');
  await page.keyboard.type('hé 漢');
  await page.keyboard.press('Enter');
  await page.keyboard.down('Control'); await page.keyboard.press('c'); await page.keyboard.up('Control');
  await page.keyboard.press('Escape');
  await new Promise((x) => setTimeout(x, 300));
  r.afterTyping = await status();
  for (const name of ['TUI redraw', '50k-line burst']) {
    const btns = await page.$$('.toolbar button');
    for (const b of btns) if ((await b.evaluate((e) => e.textContent)).includes(name)) { await b.click(); break; }
    try { await page.waitForFunction((n) => (n === 'TUI redraw' ? /fps/ : /MB\/s/).test(document.querySelector('p.status')?.textContent ?? ''), { timeout: 180000 }, name); } catch { }
    r[name] = await status();
  }
  await page.screenshot({ path: `/workspace/screenshots/lab/${slug}-after.png` });
  r.csp = [...new Set(await page.evaluate(() => window.__csp))].slice(0, 8);
  r.logs = [...new Set(logs)].slice(0, 6);
  out.push(r);
  await page.close();
}
await browser.close();
console.log(JSON.stringify(out, null, 1));
