// Verifies the staged Pages output directory (_site) so missing files,
// broken sitemap/llms.txt URLs, invalid JSON-LD, or missing discovery links
// fail the CI build before deployment.
import { access, readFile } from 'node:fs/promises';
import path from 'node:path';
import { GUIDES, SITE_URL } from './guides.mjs';

const siteDir = path.resolve(process.argv[2] ?? '_site');
const errors = [];

function fail(message) {
  errors.push(message);
}

async function readRequired(relPath) {
  const full = path.join(siteDir, relPath);
  try {
    const content = await readFile(full, 'utf8');
    if (content.trim().length === 0) fail(`${relPath}: file is empty`);
    return content;
  } catch {
    fail(`${relPath}: missing file`);
    return '';
  }
}

async function assertUrlResolvesToFile(rawUrl, sourceLabel) {
  if (!rawUrl.startsWith(`${SITE_URL}/`)) {
    fail(`${sourceLabel}: unexpected host in ${rawUrl}`);
    return;
  }
  const urlPath = rawUrl.slice(SITE_URL.length).split('#')[0];
  const rel = urlPath.endsWith('/') ? `${urlPath.slice(1)}index.html` : urlPath.slice(1);
  try {
    await access(path.join(siteDir, rel));
  } catch {
    fail(`${sourceLabel}: ${rawUrl} -> missing ${rel}`);
  }
}

const indexHtml = await readRequired('index.html');
const robotsTxt = await readRequired('robots.txt');
const sitemapXml = await readRequired('sitemap.xml');
const llmsTxt = await readRequired('llms.txt');
const llmsFullTxt = await readRequired('llms-full.txt');
await readRequired('404.html');
await readRequired('docs/index.html');
await readRequired('legal/index.html');

// robots.txt
if (!robotsTxt.includes(`Sitemap: ${SITE_URL}/sitemap.xml`)) {
  fail(`robots.txt: missing Sitemap: ${SITE_URL}/sitemap.xml`);
}

// sitemap.xml
if (!sitemapXml.startsWith('<?xml version="1.0" encoding="UTF-8"?>') || !sitemapXml.includes('</urlset>')) {
  fail('sitemap.xml: malformed XML envelope');
}
const locs = [...sitemapXml.matchAll(/<loc>([^<]+)<\/loc>/g)].map((m) => m[1]);
if (locs.length === 0) fail('sitemap.xml: contains no <loc> entries');
if (new Set(locs).size !== locs.length) fail('sitemap.xml: contains duplicate <loc> entries');
for (const required of [`${SITE_URL}/`, `${SITE_URL}/docs/`, `${SITE_URL}/legal/`, ...GUIDES.map((g) => `${SITE_URL}/docs/${g.slug}/`)]) {
  if (!locs.includes(required)) fail(`sitemap.xml: missing required URL ${required}`);
}
for (const loc of locs) {
  await assertUrlResolvesToFile(loc, 'sitemap.xml');
}

// llms.txt
if (!llmsTxt.startsWith('# arazzo-maestro\n')) fail('llms.txt: must start with "# arazzo-maestro"');
if (!llmsTxt.includes('\n> ')) fail('llms.txt: missing blockquote summary');
const siteUrlsInLlms = [...llmsTxt.matchAll(/https:\/\/arazzo-maestro\.dev[^\s)>]+/g)].map((m) => m[0]);
if (siteUrlsInLlms.length === 0) fail('llms.txt: contains no site URLs');
for (const url of new Set(siteUrlsInLlms)) {
  await assertUrlResolvesToFile(url, 'llms.txt');
}

// llms-full.txt and Markdown mirrors
if (llmsFullTxt.includes('<div class="table-scroll"')) {
  fail('llms-full.txt: contains Starlight HTML table wrapper');
}
for (const guide of GUIDES) {
  const md = await readRequired(`docs/${guide.slug}.md`);
  if (md.includes('<div class="table-scroll"')) {
    fail(`docs/${guide.slug}.md: contains Starlight HTML table wrapper`);
  }
  if (!llmsFullTxt.includes(`${SITE_URL}/docs/${guide.slug}.md`)) {
    fail(`llms-full.txt: missing section for ${guide.slug}`);
  }
}

// Landing page discovery hints & JSON-LD
for (const needle of [
  'rel="sitemap"',
  'href="/sitemap.xml"',
  'rel="alternate"',
  'type="text/markdown"',
  'href="/llms.txt"',
]) {
  if (!indexHtml.includes(needle)) fail(`index.html: missing ${needle}`);
}

const scriptTags = [...indexHtml.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)];
if (scriptTags.length !== 1) {
  fail(`index.html: expected exactly 1 JSON-LD <script> block, found ${scriptTags.length}`);
} else {
  const [, attrs, body] = scriptTags[0];
  if (!/type="application\/ld\+json"/i.test(attrs) || /\bsrc=/i.test(attrs)) {
    fail('index.html: <script> must be an inline application/ld+json block');
  }
  try {
    const data = JSON.parse(body);
    if (data['@context'] !== 'https://schema.org' || data['@type'] !== 'SoftwareApplication') {
      fail('index.html: JSON-LD must declare @context https://schema.org and @type SoftwareApplication');
    }
    if (!data.name || !data.url || !/^\d+\.\d+\.\d+$/.test(String(data.softwareVersion ?? ''))) {
      fail('index.html: JSON-LD missing name, url, or semver softwareVersion');
    }
  } catch (err) {
    fail(`index.html: invalid JSON-LD (${err.message})`);
  }
}

// Docs pages discovery hints
for (const guide of GUIDES) {
  const html = await readRequired(`docs/${guide.slug}/index.html`);
  if (!html.includes('href="/llms.txt"') || !html.includes('href="/sitemap.xml"')) {
    fail(`docs/${guide.slug}/index.html: missing discovery <link> tags`);
  }
}

if (errors.length > 0) {
  for (const err of errors) console.error(`ERROR: ${err}`);
  process.exit(1);
}
console.log(`verify-site: OK (${locs.length} sitemap URLs, ${GUIDES.length} Markdown mirrors, llms.txt ${llmsTxt.length} B, llms-full.txt ${llmsFullTxt.length} B)`);
