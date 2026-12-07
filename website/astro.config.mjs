import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

// Served under /docs/ next to the landing page on the same GitHub Pages site.
export default defineConfig({
  site: 'https://arazzo-maestro.dev',
  base: '/docs',
  integrations: [
    starlight({
      title: 'arazzo-maestro',
      description: 'Guides for arazzo-maestro: lint, render and test Arazzo workflows from one Go binary.',
      // Social previews reuse the landing page's 1200x630 card.
      head: [
        { tag: 'link', attrs: { rel: 'sitemap', type: 'application/xml', href: '/sitemap.xml' } },
        { tag: 'link', attrs: { rel: 'alternate', type: 'text/markdown', href: '/llms.txt', title: 'LLM-friendly documentation' } },
        { tag: 'meta', attrs: { property: 'og:image', content: 'https://arazzo-maestro.dev/og-image.png' } },
        { tag: 'meta', attrs: { property: 'og:image:width', content: '1200' } },
        { tag: 'meta', attrs: { property: 'og:image:height', content: '630' } },
        {
          tag: 'meta',
          attrs: {
            property: 'og:image:alt',
            content: 'arazzo-maestro banner: an Arazzo workflow woven as a tapestry, with its validator, renderer, functional and performance test features',
          },
        },
      ],
      logo: { light: './src/assets/logo-light.svg', dark: './src/assets/logo-dark.svg' },
      favicon: '/favicon.svg',
      customCss: ['./src/styles/brand.css'],
      // Adds the way back to the landing page next to the GitHub icon, and
      // the legal notice link under every page.
      components: {
        SocialIcons: './src/components/SocialIcons.astro',
        Footer: './src/components/Footer.astro',
      },
      expressiveCode: {
        // Wrapped lines never scroll sideways: nothing to reach by keyboard, and
        // the text reflows at 320px (WCAG 1.4.10).
        defaultProps: { wrap: true },
        styleOverrides: {
          codeBackground: ({ theme }) => (theme.type === 'dark' ? '#080c1b' : '#efe5cf'),
          borderColor: ({ theme }) => (theme.type === 'dark' ? '#263259' : '#afaba4'),
        },
      },
      social: [
        { icon: 'github', label: 'GitHub', href: 'https://github.com/emmanuelperu/arazzo-maestro' },
      ],
      sidebar: [
        { label: 'Getting started', link: '/getting-started/' },
        { label: 'CLI reference', link: '/cli/' },
        { label: 'Test generation', link: '/test-generation/' },
        { label: 'Recipes', link: '/recipes/' },
        { label: 'Spec compliance', link: '/spec-compliance/' },
      ],
    }),
  ],
});
