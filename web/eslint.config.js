// Flat-конфиг ESLint (v9). Линтится только src — ровно то, что покрыто
// tsconfig.json: typed-правила требуют, чтобы файл входил в TS-проект.
import js from '@eslint/js'
import globals from 'globals'
import react from 'eslint-plugin-react'
import reactHooks from 'eslint-plugin-react-hooks'
import reactRefresh from 'eslint-plugin-react-refresh'
import tseslint from 'typescript-eslint'
import prettier from 'eslint-config-prettier'

export default tseslint.config(
  { ignores: ['dist', 'eslint.config.js'] },
  {
    files: ['src/**/*.{ts,tsx}'],
    extends: [
      js.configs.recommended,
      // Типизированный набор: без информации о типах не работают no-floating-promises,
      // no-misused-promises и no-unsafe-*, а они здесь основные.
      ...tseslint.configs.recommendedTypeChecked,
      react.configs.flat.recommended,
      react.configs.flat['jsx-runtime'],
      reactHooks.configs.flat['recommended-latest'],
    ],
    languageOptions: {
      ecmaVersion: 2020,
      globals: globals.browser,
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    settings: { react: { version: 'detect' } },
    plugins: {
      react,
      'react-refresh': reactRefresh,
    },
    rules: {
      // Vite HMR: компонент должен быть единственным экспортом модуля,
      // константы (лимиты валидации) разрешаем.
      'react-refresh/only-export-components': ['warn', { allowConstantExport: true }],
      // isolatedModules: true — типы обязаны импортироваться как типы.
      '@typescript-eslint/consistent-type-imports': 'error',
      '@typescript-eslint/no-floating-promises': 'error',
      '@typescript-eslint/no-misused-promises': 'error',
    },
  },
  {
    // Конфиг сборки вне tsconfig include — линтуется без typed-правил.
    files: ['vite.config.ts'],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    languageOptions: {
      globals: globals.node,
    },
  },
  // Отключает правила ESLint, спорящие с Prettier. Должен быть последним.
  prettier,
)
