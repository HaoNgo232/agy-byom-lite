// Compiles Tailwind CSS + daisyUI for BYOM Studio and inlines the result into
// plugin/sidecars/byom_studio/ui.html, which stays a single self-contained file.
//
//   cd tools/studio-ui && npm install && npm run build
//
import { execFileSync, spawn } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(here, '..', '..');
const cssInput = join(here, 'studio.css');
const cssOutput = join(here, 'studio.build.css');
const htmlPath = join(repoRoot, 'plugin', 'sidecars', 'byom_studio', 'ui.html');
const distHtmlPath = join(repoRoot, 'internal', 'plugin', 'dist', 'sidecars', 'byom_studio', 'ui.html');
const cliPath = join(here, 'node_modules', '@tailwindcss', 'cli', 'dist', 'index.mjs');

const START = '/* studio:css:start */';
const END = '/* studio:css:end */';
const watch = process.argv.includes('--watch');

function readParts() {
  const html = readFileSync(htmlPath, 'utf8');
  const start = html.indexOf(START);
  const end = html.indexOf(END);
  if (start === -1 || end === -1 || end < start) {
    throw new Error(`Missing ${START} / ${END} markers in ${htmlPath}`);
  }
  return {
    before: html.slice(0, start + START.length),
    after: html.slice(end),
  };
}

// The compiled CSS lives inside the page Tailwind scans, so strip it before a
// compile: otherwise classes that no longer exist in the markup would be kept
// alive by the previous build's own output.
function writeStripped(parts) {
  writeFileSync(htmlPath, parts.before + '\n' + parts.after, 'utf8');
}

function inject(parts) {
  const css = readFileSync(cssOutput, 'utf8').trim();
  const html = parts.before + '\n' + css + '\n' + parts.after;
  writeFileSync(htmlPath, html, 'utf8');
  if (existsSync(dirname(distHtmlPath))) {
    mkdirSync(dirname(distHtmlPath), { recursive: true });
    copyFileSync(htmlPath, distHtmlPath);
  }
  console.log(`[studio-ui] inlined ${(css.length / 1024).toFixed(1)} KiB CSS into ui.html`);
}

function compile() {
  const original = readFileSync(htmlPath, 'utf8');
  const parts = readParts();
  writeStripped(parts);
  try {
    execFileSync(process.execPath, [cliPath, '--input', cssInput, '--output', cssOutput, '--minify'], {
      cwd: here,
      stdio: 'inherit',
    });
    inject(parts);
  } catch (err) {
    // Put the original page back so a failed compile never leaves a blank style block.
    writeFileSync(htmlPath, original, 'utf8');
    throw err;
  }
  rmSync(cssOutput, { force: true });
}

if (!existsSync(cliPath)) {
  console.error('[studio-ui] Dependencies missing. Run: cd tools/studio-ui && npm install');
  process.exit(1);
}

if (watch) {
  // Poll the HTML and stylesheet: recompile and re-inline whenever either changes.
  let lastHtml = readFileSync(htmlPath, 'utf8');
  let lastCss = readFileSync(cssInput, 'utf8');
  let running = false;
  const tick = () => {
    if (running) return;
    const html = readFileSync(htmlPath, 'utf8');
    const css = readFileSync(cssInput, 'utf8');
    if (html === lastHtml && css === lastCss) return;
    running = true;
    try {
      lastHtml = html;
      lastCss = css;
      compile();
      lastHtml = readFileSync(htmlPath, 'utf8');
      console.log('[studio-ui] rebuilt');
    } catch (err) {
      console.error(err.message);
    } finally {
      running = false;
    }
  };
  tick();
  setInterval(tick, 400);
} else {
  compile();
}
