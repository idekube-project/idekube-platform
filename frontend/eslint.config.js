import js from '@eslint/js'
import prettier from 'eslint-config-prettier'
import vue from 'eslint-plugin-vue'
import globals from 'globals'
import ts from 'typescript-eslint'

export default ts.config(
  { ignores: ['dist', 'src/api/*.d.ts', 'src/api/schema.ts'] },
  js.configs.recommended,
  ...ts.configs.recommended,
  ...vue.configs['flat/recommended'],
  {
    languageOptions: {
      globals: globals.browser,
      parserOptions: { parser: ts.parser },
    },
    rules: {
      'vue/multi-word-component-names': 'off',
      'vue/require-default-prop': 'off',
      // Every user-facing string goes through vue-i18n.
      'vue/no-bare-strings-in-template': [
        'error',
        {
          allowlist: [
            '(',
            ')',
            ',',
            '.',
            '&',
            '+',
            '-',
            '=',
            '*',
            '/',
            '#',
            '%',
            '!',
            '?',
            ':',
            '[',
            ']',
            '{',
            '}',
            '<',
            '>',
            '·',
            '…',
            '—',
            '|',
            '×',
            '→',
            '~',
            '@',
            '$',
            'vCPU',
          ],
        },
      ],
      // Colours come from the design tokens of src/styles, which both themes define;
      // white and black, the same in both, are allowed.
      'vue/no-restricted-class': [
        'error',
        '/^(bg|text|border|ring|fill|stroke|from|to|via|outline|divide|decoration|accent|caret|placeholder|shadow)-(slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)(-\\d+)?(\\/\\d+)?$/',
      ],
      // Requests go through the generated client in src/api.
      'no-restricted-globals': [
        'error',
        { name: 'fetch', message: 'Call the API through src/api.' },
      ],
      // A query's key says what it fetches: queries are made in src/api, by
      // apiQuery for an endpoint, so that two queries share a key only when
      // they fetch the same, and are invalidated by resource.
      'no-restricted-syntax': [
        'error',
        {
          selector: 'Property[key.name="queryKey"]',
          message: 'Make the query with apiQuery, or add one to src/api.',
        },
      ],
      // Reka UI is wrapped once, in src/components/ui.
      'no-restricted-imports': [
        'error',
        { paths: [{ name: 'reka-ui', message: 'Use or add a component of src/components/ui.' }] },
      ],
    },
  },
  {
    files: ['src/api/**'],
    rules: { 'no-restricted-globals': 'off', 'no-restricted-syntax': 'off' },
  },
  {
    files: ['src/components/ui/**', 'src/App.vue'],
    rules: { 'no-restricted-imports': 'off' },
  },
  prettier,
)
