import { defineConfig } from 'oxfmt'

export default defineConfig({
  semi: false,
  singleQuote: true,
  tabWidth: 2,
  trailingComma: 'all',
  printWidth: 120,
  ignorePatterns: ['dist', 'node_modules', 'src/components/ui', 'src/components/icons', 'src/mascots'],
})
