import { defineConfig } from 'vitepress'

const repo = 'https://github.com/Joessst-Dev/faehigkeiten'

export default defineConfig({
  title: 'faehigkeiten',
  description:
    'Install agent skills from skill repositories into many coding agents at once, and keep them up to date.',
  lang: 'en-US',
  base: '/faehigkeiten/',
  cleanUrls: true,
  lastUpdated: true,
  // head links are not prefixed with base
  head: [['link', { rel: 'icon', type: 'image/svg+xml', href: '/faehigkeiten/favicon.svg' }]],

  themeConfig: {
    nav: [
      { text: 'Guide', link: '/guide/getting-started', activeMatch: '/guide/' },
      { text: 'Reference', link: '/reference/cli', activeMatch: '/reference/' },
      { text: 'Releases', link: `${repo}/releases` },
    ],

    sidebar: [
      {
        text: 'Introduction',
        items: [
          { text: 'Getting started', link: '/guide/getting-started' },
          { text: 'Installation', link: '/guide/installation' },
          { text: 'Terminal UI', link: '/guide/tui' },
        ],
      },
      {
        text: 'Keeping skills up to date',
        items: [
          { text: 'Update tracking', link: '/guide/update-tracking' },
          { text: 'Versions and pinning', link: '/guide/versions' },
          { text: 'Managing existing skills', link: '/guide/existing-skills' },
          { text: 'Working alongside npx skills', link: '/guide/npx-skills' },
        ],
      },
      {
        text: 'Bundles',
        items: [
          { text: 'Bundles', link: '/guide/bundles' },
          { text: 'Bundle repositories', link: '/guide/bundle-repositories' },
        ],
      },
      {
        text: 'More',
        items: [
          { text: 'Previewing skills', link: '/guide/preview' },
          { text: 'Licenses', link: '/guide/licenses' },
        ],
      },
      {
        text: 'Reference',
        items: [
          { text: 'CLI commands', link: '/reference/cli' },
          { text: 'Lockfile', link: '/reference/lockfile' },
          { text: 'Configuration', link: '/reference/configuration' },
          { text: 'Agents', link: '/reference/agents' },
        ],
      },
      {
        text: 'Project',
        items: [{ text: 'Development', link: '/development' }],
      },
    ],

    socialLinks: [{ icon: 'github', link: repo }],

    editLink: {
      pattern: `${repo}/edit/main/docs/:path`,
      text: 'Edit this page on GitHub',
    },

    search: { provider: 'local' },

    outline: [2, 3],

    footer: {
      message: 'Released under the MIT License.',
      copyright: '© 2026 Joessst-Dev',
    },
  },
})
