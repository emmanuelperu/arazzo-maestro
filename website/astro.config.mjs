import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

// Served under /docs/ next to the landing page on the same GitHub Pages site.
export default defineConfig({
  site: 'https://arazzo-maestro.dev',
  base: '/docs',
  integrations: [
    starlight({
      title: 'arazzo-maestro',
      logo: { light: './src/assets/logo-light.svg', dark: './src/assets/logo-dark.svg' },
      favicon: '/favicon.svg',
      customCss: ['./src/styles/brand.css'],
      // Adds the way back to the landing page next to the GitHub icon.
      components: { SocialIcons: './src/components/SocialIcons.astro' },
      expressiveCode: {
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
