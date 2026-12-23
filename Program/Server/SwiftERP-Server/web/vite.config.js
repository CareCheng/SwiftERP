import { defineConfig } from 'vite'

export default defineConfig(({ mode }) => ({
  base: mode === 'desktop' ? './' : '/',
  define: { __SWIFTERP_DESKTOP__: JSON.stringify(mode === 'desktop') },
  build: {
    target: ['safari16', 'chrome105', 'firefox110'],
    license: { fileName: 'THIRD-PARTY-WEB.md' },
  },
}))
