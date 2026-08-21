import eslint from '@eslint/js';
import prettier from 'eslint-config-prettier';
import typescriptEslint from 'typescript-eslint';

export default typescriptEslint.config(
	{
		ignores: ['coverage', 'dist']
	},
	eslint.configs.recommended,
	{
		files: ['**/*.ts'],
		extends: [...typescriptEslint.configs.recommendedTypeChecked],
		languageOptions: {
			parserOptions: {
				projectService: true,
				tsconfigRootDir: import.meta.dirname
			}
		}
	},
	prettier
);
