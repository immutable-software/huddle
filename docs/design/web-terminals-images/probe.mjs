import puppeteer from 'puppeteer-core';
const browser = await puppeteer.launch({ executablePath: process.env.CHROME, headless: true, args: ['--no-sandbox', '--enable-unsafe-swiftshader'] });
const res = {};
async function open(url) {
  const page = await browser.newPage();
  await page.setViewport({ width: 1280, height: 900 });
  await page.evaluateOnNewDocument(() => { window.__csp = []; document.addEventListener('securitypolicyviolation', (e) => window.__csp.push(`${e.violatedDirective} ${e.sourceFile?.split('/').pop()}:${e.lineNumber}`)); });
  await page.goto(url, { waitUntil: 'networkidle0' });
  return page;
}
// Baseline: the app's own pages.
for (const u of ['/', '/account/appearance']) { const p = await open('http://localhost:4173' + u); await new Promise((r) => setTimeout(r, 1000)); res['baseline ' + u] = await p.evaluate(() => window.__csp); await p.close(); }
// Lab page before any terminal mounts: block the library chunks? Instead record violations by time.
for (const [lib, renderer] of [['xterm.js', 'dom'], ['wterm', 'dom']]) {
  const p = await open('http://localhost:4173/lab/terminals');
  for (const t of await p.$$('[role=tab]')) if ((await t.evaluate((e) => e.textContent)).includes(lib)) await t.click();
  await p.select('select', renderer);
  await p.waitForFunction(() => /renderer dom/.test(document.querySelector('p.status')?.textContent ?? ''));
  await new Promise((r) => setTimeout(r, 800));
  res[`${lib} ${renderer}`] = await p.evaluate(() => {
    const host = document.querySelector('[data-testid=terminal-host]');
    const spans = [...host.querySelectorAll('span')];
    const coloured = spans.filter((s) => { const c = getComputedStyle(s); return c.backgroundColor !== 'rgba(0, 0, 0, 0)' && c.backgroundColor !== getComputedStyle(host).backgroundColor; }).length;
    const withAttr = spans.filter((s) => s.hasAttribute('style')).length;
    const classes = spans.filter((s) => /xterm-(fg|bg)-/.test(s.className)).length;
    return { spans: spans.length, withStyleAttr: withAttr, colourClassed: classes, computedColouredBg: coloured, violations: [...new Set(window.__csp)] };
  });
  await p.close();
}
await browser.close();
console.log(JSON.stringify(res, null, 1));
