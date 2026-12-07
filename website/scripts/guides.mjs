import { readFile } from 'node:fs/promises';

export const SITE_URL = 'https://arazzo-maestro.dev';
export const REPO_URL = 'https://github.com/emmanuelperu/arazzo-maestro';
export const REPO_BLOB = `${REPO_URL}/blob/main/`;

export const GUIDES = [
  { file: 'GETTING_STARTED.md', slug: 'getting-started', label: 'Getting started' },
  { file: 'CLI.md', slug: 'cli', label: 'CLI reference' },
  { file: 'TEST_GENERATION.md', slug: 'test-generation', label: 'Test generation' },
  { file: 'RECIPES.md', slug: 'recipes', label: 'Recipes' },
  { file: 'SPEC_COMPLIANCE.md', slug: 'spec-compliance', label: 'Spec compliance' },
];

const slugByFile = Object.fromEntries(GUIDES.map((g) => [g.file, g.slug]));

// The first prose paragraph, as plain text, becomes the page description
// (meta description, social previews and llms.txt entries).
export function describe(markdown) {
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

export function rewriteLinks(body, sourceFile, mode) {
  return body
    // Repository links first: guide links below also start with "../".
    .replace(/\]\(\.\.\/([^)]+)\)/g, (_, path) => `](${REPO_BLOB}${path})`)
    .replace(/\]\(([A-Z_]+\.md)(#[^)]*)?\)/g, (_, file, anchor = '') => {
      const slug = slugByFile[file];
      if (!slug) throw new Error(`docs/${sourceFile}: link to ${file}, which is not published`);
      if (mode === 'markdown') return `](${SITE_URL}/docs/${slug}.md${anchor})`;
      return `](../${slug}/${anchor})`;
    });
}

export async function loadGuides() {
  const result = [];
  for (const guide of GUIDES) {
    const raw = (await readFile(new URL(`../../docs/${guide.file}`, import.meta.url), 'utf8')).replace(/\r\n/g, '\n');
    const heading = raw.match(/^# (.+)\n/m);
    if (!heading) throw new Error(`docs/${guide.file}: no "# " title heading`);
    const body = raw.replace(heading[0], '');
    const description = describe(body);
    result.push({
      ...guide,
      title: heading[1].trim(),
      description,
      body,
    });
  }
  return result;
}
