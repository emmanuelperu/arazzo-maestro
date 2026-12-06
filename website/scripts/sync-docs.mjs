// Copies the guides from the repository's docs/ (the single source, read as-is
// on GitHub) into Starlight's content folder: the first "# " heading becomes
// the frontmatter title, links between guides become site links, links to
// other repository files become GitHub links, and tables get a scroll wrapper.
import { readFile, writeFile } from 'node:fs/promises';

const repoBlob = 'https://github.com/emmanuelperu/arazzo-maestro/blob/main/';
const guides = {
  'GETTING_STARTED.md': 'getting-started',
  'CLI.md': 'cli',
  'TEST_GENERATION.md': 'test-generation',
  'RECIPES.md': 'recipes',
  'SPEC_COMPLIANCE.md': 'spec-compliance',
};

// A wide table scrolls sideways; the wrapper is focusable so keyboard users
// can scroll it (WCAG 2.1.1), and named after the closest heading.
function wrapTables(markdown) {
  const out = [];
  let inFence = false;
  let inTable = false;
  let heading = 'Table';
  let indent = '';
  for (const line of markdown.split('\n')) {
    if (/^\s*(```|~~~)/.test(line)) inFence = !inFence;
    if (!inFence && /^#{1,6} /.test(line)) heading = line.replace(/^#+ /, '').replace(/[`*"<>]/g, '');
    // An indented table sits in a list item: the wrapper keeps its indent.
    const row = !inFence && line.match(/^(\s*)\|/);
    const isRow = Boolean(row);
    if (isRow && !inTable) {
      indent = row[1];
      out.push(`${indent}<div class="table-scroll" tabindex="0" role="region" aria-label="${heading} table">`, '');
    }
    if (!isRow && inTable) out.push('', `${indent}</div>`);
    inTable = isRow;
    out.push(line);
  }
  if (inTable) out.push('', `${indent}</div>`);
  return out.join('\n');
}

// The first prose paragraph, as plain text, becomes the page description
// (meta description and social previews).
function describe(markdown) {
  const paragraph = markdown
    .split(/\n\s*\n/)
    .find((block) => /^[A-Za-z`*\[]/.test(block.trim()) && !block.trim().startsWith('```'));
  if (!paragraph) return '';
  const text = paragraph
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/[`*]/g, '')
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/:$/, '.');
  return text.length <= 160 ? text : `${text.slice(0, text.lastIndexOf(' ', 157))}...`;
}

for (const [source, slug] of Object.entries(guides)) {
  const markdown = await readFile(new URL(`../../docs/${source}`, import.meta.url), 'utf8');
  const heading = markdown.match(/^# (.+)\n/m);
  if (!heading) throw new Error(`docs/${source}: no "# " title heading`);
  const body = markdown
    .replace(heading[0], '')
    // Repository links first: the guide links below also start with "../".
    .replace(/\]\(\.\.\/([^)]+)\)/g, (_, path) => `](${repoBlob}${path})`)
    .replace(/\]\(([A-Z_]+\.md)(#[^)]*)?\)/g, (link, file, anchor = '') => {
      if (!guides[file]) throw new Error(`docs/${source}: link to ${file}, which is not published`);
      return `](../${guides[file]}/${anchor})`;
    });
  const description = describe(body);
  const page = `---\ntitle: ${JSON.stringify(heading[1])}\ndescription: ${JSON.stringify(description)}\n---\n${wrapTables(body)}`;
  await writeFile(new URL(`../src/content/docs/${slug}.md`, import.meta.url), page);
}
