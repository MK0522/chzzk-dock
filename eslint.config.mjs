import js from '@eslint/js';
import globals from 'globals';

export default [
  {
    files: ['ui/stats-dock/js/**/*.js'],
    languageOptions: {
      ecmaVersion: 2024,
      sourceType: 'module',
      globals: {
        ...globals.browser,
        chzzkApi: 'readonly',
        apiFetch: 'readonly',
        initDockThemeSync: 'readonly',
      },
    },
    rules: {
      ...js.configs.recommended.rules,
      'no-empty': ['error', { allowEmptyCatch: true }],
      'no-unused-vars': ['error', { argsIgnorePattern: '^_', caughtErrorsIgnorePattern: '^_' }],
    },
  },
];
