#!/usr/bin/env node
// Prüft an der laufenden Demo (demo/demo.sh), dass die Titelzeile nie abschneidet
// und der Werkzeugblock nie umbricht. Je Breite wird der Titel gesetzt und gemessen:
// kein text-overflow: ellipsis, kein Überlauf des <h1>, alle Kinder von
// .masthead-tools in einer Zeile. Ausgabe je Prüfung eine Zeile, Exit 1 bei Fehler.
//
//   node dashboard/test/browser/title-row.mjs
//   node dashboard/test/browser/title-row.mjs --url https://localhost:18200 --password smoketest1234
import { chromium } from 'playwright';

function parseArgs(argv) {
  const args = { url: 'https://localhost:18200', password: 'smoketest1234' };
  for (let i = 0; i < argv.length; i++) {
    const [flag, inlineValue] = argv[i].split(/=(.*)/s);
    const value = inlineValue ?? argv[++i];
    if (flag === '--url') args.url = value.replace(/\/$/, '');
    else if (flag === '--password') args.password = value;
    else throw new Error(`unbekannte Option: ${flag}`);
  }
  return args;
}

const SHORT_TITLE = 'Werkstatt Energiezentrale Nord';
const LONG_TITLE = 'Energiezentrale Nord mit einem langen Titel fuer den Breitentest, Haus Ost'.slice(0, 64);

const checks = [
  { width: 390, label: 'Handy', title: SHORT_TITLE },
  { width: 1280, label: 'Desktop, 64 Zeichen', title: LONG_TITLE },
];

const measure = page => page.evaluate(() => {
  const h1 = document.querySelector('h1[data-masthead-title]');
  const tools = document.querySelector('.masthead-tools');
  const style = getComputedStyle(h1);
  const boxes = tools ? [...tools.children].filter(el => el.offsetParent !== null).map(el => el.getBoundingClientRect()) : [];
  // Umbruch: zwei Kinder überlappen sich in der Senkrechten nicht.
  const wrapped = boxes.some((a, i) => boxes.some((b, j) => j > i && (a.bottom <= b.top || b.bottom <= a.top)));
  return {
    textOverflow: style.textOverflow,
    scrollWidth: h1.scrollWidth,
    clientWidth: h1.clientWidth,
    wrapped,
    toolsCount: boxes.length,
  };
});

const args = parseArgs(process.argv.slice(2));
const browser = await chromium.launch({ args: ['--no-sandbox'] });
let failed = false;
try {
  for (const { width, label, title } of checks) {
    const ctx = await browser.newContext({
      ignoreHTTPSErrors: true,
      extraHTTPHeaders: { 'X-Forwarded-Proto': 'https' },
      viewport: { width, height: 860 },
    });
    await ctx.request.post(`${args.url}/api/v1/auth/login`, { data: { username: 'admin', password: args.password } });
    const page = await ctx.newPage();
    await page.goto(`${args.url}/`, { waitUntil: 'networkidle' });
    await page.waitForSelector('#login-form', { state: 'detached', timeout: 15000 }).catch(() => {});
    await page.waitForTimeout(1000);
    await page.evaluate(text => {
      document.querySelector('h1[data-masthead-title]').textContent = text;
    }, title);
    await page.waitForTimeout(300);
    const m = await measure(page);
    const tag = `${width}px ${label} (${title.length} Zeichen)`;

    if (m.textOverflow === 'ellipsis') {
      failed = true;
      console.log(`FEHL ${tag}: text-overflow ist ellipsis`);
    } else {
      console.log(`OK   ${tag}: text-overflow ${m.textOverflow}`);
    }
    if (m.scrollWidth > m.clientWidth + 1) {
      failed = true;
      console.log(`FEHL ${tag}: h1 scrollWidth ${m.scrollWidth} > clientWidth ${m.clientWidth}`);
    } else {
      console.log(`OK   ${tag}: h1 ohne Überlauf (${m.scrollWidth}/${m.clientWidth} px)`);
    }
    if (m.wrapped) {
      failed = true;
      console.log(`FEHL ${tag}: .masthead-tools bricht um (Kinder überlappen sich nicht in der Senkrechten, ${m.toolsCount} Kinder)`);
    } else {
      console.log(`OK   ${tag}: .masthead-tools in einer Zeile (${m.toolsCount} Kinder)`);
    }
    await ctx.close();
  }
} finally {
  await browser.close();
}
process.exit(failed ? 1 : 0);
