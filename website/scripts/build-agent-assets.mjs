// Builds deterministic, agent- and crawler-facing static assets from the
// single-source docs/ guides and Starlight's build output:
//   - website/dist/<slug>.md            clean Markdown mirror per guide
//   - website/dist-root/robots.txt      RFC 9309 directives + root sitemap
//   - website/dist-root/sitemap.xml     unified root + /docs/* sitemap
//   - website/dist-root/llms.txt        llmstxt.org index
//   - website/dist-root/llms-full.txt   single-request concatenated docs
import { access, mkdir, readFile, writeFile } from 'node:fs/promises';
import { GUIDES, REPO_BLOB, REPO_URL, SITE_URL, loadGuides, rewriteLinks } from './guides.mjs';

const DIST_DIR = new URL('../dist/', import.meta.url);
const ROOT_DIR = new URL('../dist-root/', import.meta.url);

const EXAMPLES = [
  {
    path: 'examples/shop.arazzo.yaml',
    label: 'Shop checkout workflow',
    note: 'Happy path and failure retry against an OpenAPI contract.',
  },
  {
    path: 'examples/checkout-branching.arazzo.yaml',
    label: 'Branching checkout workflow',
    note: 'Conditional onSuccess and onFailure goto branching.',
  },
  {
    path: 'examples/auth.arazzo.yaml',
    label: 'Authenticated workflow',
    note: 'Login token chained across authenticated API calls.',
  },
  {
    path: 'examples/travel.arazzo.yaml',
    label: 'Multi-API travel workflow',
    note: 'Multiple OpenAPI sourceDescriptions on distinct hosts.',
  },
  {
    path: 'examples/order-events.arazzo.yaml',
    label: 'Event-driven order workflow (Arazzo 1.1)',
    note: 'HTTP calls combined with AsyncAPI send/receive steps.',
  },
];

const OPTIONAL_LINKS = [
  { path: 'docs/ROADMAP.md', label: 'Roadmap', note: 'Shipped features and planned work.' },
  { path: 'LICENSE', label: 'License (Apache 2.0)', note: 'Open source licensing terms.' },
];

function escapeXml(value) {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&apos;');
}

async function assertRepoFilesExist(entries) {
  for (const entry of entries) {
    await access(new URL(`../../${entry.path}`, import.meta.url));
  }
}

async function readStarlightSitemapUrls() {
  const xml = await readFile(new URL('sitemap-0.xml', DIST_DIR), 'utf8');
  return [...xml.matchAll(/<loc>([^<]+)<\/loc>/g)].map((m) => m[1].trim());
}

function buildSitemapXml(starlightUrls) {
  const starlightCanonical = [
    `${SITE_URL}/docs/`,
    ...GUIDES.map((g) => `${SITE_URL}/docs/${g.slug}/`),
  ];
  const canonical = [`${SITE_URL}/`, ...starlightCanonical, `${SITE_URL}/legal/`];
  const starlightSet = new Set(starlightUrls);
  for (const url of starlightCanonical) {
    if (!starlightSet.has(url)) {
      throw new Error(`Expected Starlight route missing from dist/sitemap-0.xml: ${url}`);
    }
  }
  const canonicalSet = new Set(canonical);
  const extras = starlightUrls.filter((u) => !canonicalSet.has(u)).sort();
  const urls = [...canonical, ...extras];
  const entries = urls.map((u) => `  <url><loc>${escapeXml(u)}</loc></url>`).join('\n');
  return `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${entries}\n</urlset>\n`;
}

function buildRobotsTxt() {
  return `User-agent: *\nAllow: /\n\nSitemap: ${SITE_URL}/sitemap.xml\n`;
}

function buildLlmsTxt(guides) {
  const docLines = guides.map(
    (g) => `- [${g.label}](${SITE_URL}/docs/${g.slug}.md): ${g.description}`,
  );
  const exampleLines = EXAMPLES.map(
    (e) => `- [${e.label}](${REPO_BLOB}${e.path}): ${e.note}`,
  );
  const optionalLines = OPTIONAL_LINKS.map(
    (o) => `- [${o.label}](${REPO_BLOB}${o.path}): ${o.note}`,
  );

  return [
    '# arazzo-maestro',
    '',
    '> Single Go binary (Apache 2.0, zero cgo) that lints Arazzo 1.0 and 1.1 workflow specifications, renders them to standalone HTML, Mermaid flowcharts, Markdown or MCP tool definitions, and generates runnable Hurl end-to-end and k6 performance tests.',
    '',
    `- Website: ${SITE_URL}/`,
    `- Documentation: ${SITE_URL}/docs/`,
    `- Full documentation in one file: ${SITE_URL}/llms-full.txt`,
    `- Source repository: ${REPO_URL}`,
    '- Core commands: `arazzo-maestro lint <file>`, `arazzo-maestro view <file> [--format html|mermaid|markdown|mcp]`, `arazzo-maestro test gen e2e|perf <file>`, `arazzo-maestro test run e2e <file>`',
    '',
    '## Documentation',
    '',
    ...docLines,
    '',
    '## Examples',
    '',
    ...exampleLines,
    '',
    '## Optional',
    '',
    ...optionalLines,
    '',
  ].join('\n');
}

function buildLlmsFullTxt(guides, cleanedBodies) {
  const header = [
    '# arazzo-maestro',
    '',
    '> Single Go binary (Apache 2.0, zero cgo) that lints Arazzo 1.0 and 1.1 workflow specifications, renders them to standalone HTML, Mermaid flowcharts, Markdown or MCP tool definitions, and generates runnable Hurl end-to-end and k6 performance tests.',
    '',
    `- Website: ${SITE_URL}/`,
    `- Documentation index: ${SITE_URL}/llms.txt`,
    `- Source repository: ${REPO_URL}`,
  ].join('\n');

  const sections = guides.map((g, i) => [
    `Source: ${SITE_URL}/docs/${g.slug}/ (Markdown: ${SITE_URL}/docs/${g.slug}.md)`,
    '',
    cleanedBodies[i].trim(),
  ].join('\n'));

  return `${header}\n\n---\n\n${sections.join('\n\n---\n\n')}\n`;
}

await assertRepoFilesExist([...EXAMPLES, ...OPTIONAL_LINKS]);
const guides = await loadGuides();
const starlightUrls = await readStarlightSitemapUrls();

await mkdir(ROOT_DIR, { recursive: true });

const cleanedBodies = [];
for (const guide of guides) {
  const cleaned = `# ${guide.title}\n\n${rewriteLinks(guide.body, guide.file, 'markdown').trim()}\n`;
  cleanedBodies.push(cleaned);
  await writeFile(new URL(`${guide.slug}.md`, DIST_DIR), cleaned);
}

await writeFile(new URL('robots.txt', ROOT_DIR), buildRobotsTxt());
await writeFile(new URL('sitemap.xml', ROOT_DIR), buildSitemapXml(starlightUrls));
await writeFile(new URL('llms.txt', ROOT_DIR), buildLlmsTxt(guides));
await writeFile(new URL('llms-full.txt', ROOT_DIR), buildLlmsFullTxt(guides, cleanedBodies));
