// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

export default defineConfig({
  site: 'https://zarldev.github.io',
  base: '/zarlmono',
  trailingSlash: 'always',
  integrations: [
    starlight({
      title: 'zarlcode / docs',
      description: 'An open-source coding harness and Go agent toolkit: usage, architecture, and reference.',
      customCss: ['./src/styles/docs.css'],
      components: {
        Head: './src/components/DocsHead.astro',
        ThemeSelect: './src/components/DocsThemeSelect.astro',
      },
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/zarldev/zarlmono' }],
      sidebar: [
        { label: '← Project overview', link: '/' },
        {
          label: 'Use zarlcode',
          items: [
            { label: 'Overview', slug: 'zarlcode' },
            { label: 'Install & first run', slug: 'zarlcode-onboarding' },
            { label: 'Your first workflow', slug: 'zarlcode-workflow' },
            { label: 'Interface guide', slug: 'zarlcode-interface' },
            { label: 'Providers & credentials', slug: 'zarlcode-providers' },
            { label: 'Sessions & transcripts', slug: 'sessions-transcripts' },
            { label: 'Safety & workspace access', slug: 'zarlcode-safety' },
            { label: 'Automation & CLI', slug: 'zarlcode-automation' },
            { label: 'Troubleshooting', slug: 'troubleshooting' },
          ],
        },
        {
          label: 'Build with zkit',
          items: [
            { label: 'Toolkit & runtime design', link: '/toolkit/' },
            { label: 'Quickstart', slug: 'getting-started' },
            { label: 'Architecture', slug: 'architecture' },
            { label: 'Examples', slug: 'examples' },
          ],
        },
        {
          label: 'Reference',
          collapsed: true,
          items: [
            { label: 'Runner', slug: 'runner' },
            { label: 'Turn lifecycle', slug: 'turn-lifecycle' },
            { label: 'Verified completion', slug: 'pursue' },
            { label: 'Shared infrastructure', slug: 'shared-infra' },
            { label: 'Sub-agent tasks', slug: 'spawn' },
            { label: 'Tool system', slug: 'tools' },
            { label: 'Code tools', slug: 'code-tools' },
            { label: 'Guardrails', slug: 'guardrails' },
            { label: 'Compaction', slug: 'compaction' },
            { label: 'Sandboxing', slug: 'sandboxing' },
            { label: 'LLM providers', slug: 'providers' },
            { label: 'Tool ecosystem', slug: 'tool-ecosystem' },
            { label: 'Foundation packages', slug: 'foundation' },
          ],
        },
        {
          label: 'Project',
          collapsed: true,
          items: [
            { label: 'Changelog', link: 'https://github.com/zarldev/zarlmono/blob/main/CHANGELOG.md' },
            { label: 'Feature coverage', slug: 'feature-coverage' },
            { label: 'SWE-bench evaluation', slug: 'swebench-eval' },
          ],
        },
      ],
    }),
  ],
});
