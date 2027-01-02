import { readdirSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import type { Plugin } from 'vite'
import { defineConfig } from 'vitepress'

const repository = 'https://github.com/stubbedev/phpelt'
const site = 'https://stubbedev.github.io'
const base = '/phpelt/'
const tagline = 'Analyze, fix, format and test PHP with one binary'
const gitHubMark =
  '<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M12 .3a12 12 0 0 0-3.8 23.4c.6.1.8-.3.8-.6v-2c-3.3.7-4-1.6-4-1.6-.6-1.4-1.4-1.8-1.4-1.8-1-.7.1-.7.1-.7 1.2.1 1.8 1.2 1.8 1.2 1 1.8 2.8 1.3 3.5 1 .1-.8.4-1.3.8-1.6-2.7-.3-5.5-1.3-5.5-6 0-1.2.5-2.3 1.3-3.1-.2-.4-.6-1.6 0-3.2 0 0 1-.3 3.4 1.2a11.5 11.5 0 0 1 6 0c2.3-1.5 3.3-1.2 3.3-1.2.6 1.6.2 2.8 0 3.2.9.8 1.3 1.9 1.3 3.2 0 4.6-2.8 5.6-5.5 5.9.5.4.9 1 .9 2.2v3.3c0 .3.1.7.8.6A12 12 0 0 0 12 .3"/></svg>'

const sections: { text: string; pages: [title: string, page: string][] }[] = [
  {
    text: 'Start',
    pages: [
      ['Getting started', 'getting-started'],
      ['Install with Composer', 'composer'],
      ['Configuration', 'configuration'],
    ],
  },
  {
    text: 'Code',
    pages: [
      ['Analyze', 'analyze'],
      ['Fix and simplify', 'fix'],
      ['Format', 'format'],
      ['What uses it', 'uses'],
      ['Review a change', 'graph'],
    ],
  },
  {
    text: 'Tests and coverage',
    pages: [
      ['Run the tests', 'coverage'],
      ['Check every change', 'check'],
      ['What a change leaves untested', 'gate'],
      ['Only the tests a change reaches', 'impact'],
      ['Coming from opcov/phpunit', 'opcov-phpunit'],
    ],
  },
  {
    text: 'Editor',
    pages: [
      ['Editors', 'editors'],
      ['Language server', 'language-server'],
    ],
  },
  { text: 'Reference', pages: [['All commands', 'commands']] },
  {
    text: 'Project',
    pages: [
      ['Development', 'development'],
      ['Publishing the Composer package', 'composer-publishing'],
      ['Publishing the VS Code extension', 'vscode-publishing'],
      ['Publishing the Zed extension', 'zed-publishing'],
    ],
  },
]

const listed = new Set(['index', ...sections.flatMap(({ pages }) => pages.map(([, page]) => page))])
const unlisted = readdirSync(fileURLToPath(new URL('..', import.meta.url))).filter(
  (name) => name.endsWith('.md') && !listed.has(name.slice(0, -'.md'.length)),
)
if (unlisted.length > 0) {
  throw new Error(`docs/.vitepress/config.ts has no sidebar entry for: ${unlisted.join(', ')}`)
}

// The page loader of VitePress 1 asks for a lean copy of each page, which Vite 8 no longer lets it write itself.
const emitLeanPageChunks: Plugin = {
  name: 'phpelt:emit-lean-page-chunks',
  apply: 'build',
  enforce: 'post',
  generateBundle(_options, bundle) {
    if (this.environment.config.consumer !== 'client') return
    for (const chunk of Object.values(bundle)) {
      if (chunk.type !== 'chunk' || !chunk.isEntry || !chunk.facadeModuleId?.endsWith('.md')) continue
      this.emitFile({
        type: 'asset',
        fileName: chunk.fileName.replace(/\.js$/, '.lean.js'),
        source: chunk.code,
      })
    }
  },
}

export default defineConfig({
  title: 'phpelt',
  description: tagline,
  lang: 'en-US',
  base,
  cleanUrls: true,
  srcExclude: ['releases/**'],
  vite: { plugins: [emitLeanPageChunks] },
  sitemap: { hostname: `${site}${base}` },
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: `${base}logo.svg` }],
    ['meta', { name: 'theme-color', content: '#4f5b93' }],
    ['meta', { property: 'og:title', content: 'phpelt' }],
    ['meta', { property: 'og:description', content: tagline }],
    ['meta', { property: 'og:image', content: `${site}${base}social.png` }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
  ],
  markdown: { theme: { light: 'github-light', dark: 'github-dark' } },
  themeConfig: {
    logo: '/logo.svg',
    nav: [
      { text: 'Guide', link: '/getting-started', activeMatch: '^/(?!$|commands|editors)' },
      { text: 'Commands', link: '/commands' },
      { text: 'Editors', link: '/editors' },
    ],
    sidebar: sections.map(({ text, pages }) => ({
      text,
      items: pages.map(([title, page]) => ({ text: title, link: `/${page}` })),
    })),
    outline: { level: [2, 3] },
    search: { provider: 'local' },
    editLink: { pattern: `${repository}/edit/main/docs/:path`, text: 'Edit this page on GitHub' },
    socialLinks: [{ icon: { svg: gitHubMark }, link: repository, ariaLabel: 'GitHub' }],
    footer: {
      message: `Released under the <a href="${repository}/blob/main/LICENSE">MIT License</a>.`,
    },
  },
})
