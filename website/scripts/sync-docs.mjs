// Copies the guides from the repository's docs/ (the single source, read as-is
// on GitHub) into Starlight's content folder: the first "# " heading becomes
// the frontmatter title, links between guides become site links, links to
// other repository files become GitHub links, and tables get a scroll wrapper.
import { writeFile } from 'node:fs/promises';
import { loadGuides, rewriteLinks } from './guides.mjs';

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

const guides = await loadGuides();
for (const guide of guides) {
  const body = rewriteLinks(guide.body, guide.file, 'starlight');
  const page = `---\ntitle: ${JSON.stringify(guide.title)}\ndescription: ${JSON.stringify(guide.description)}\n---\n${wrapTables(body)}`;
  await writeFile(new URL(`../src/content/docs/${guide.slug}.md`, import.meta.url), page);
}
