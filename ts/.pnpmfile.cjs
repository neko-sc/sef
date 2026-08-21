module.exports = {
	hooks: {
		readPackage(packageManifest) {
			const usesTypeScript =
				packageManifest.peerDependencies?.typescript !== undefined &&
				(packageManifest.name === 'typescript-eslint' ||
					packageManifest.name === 'ts-api-utils' ||
					packageManifest.name?.startsWith('@typescript-eslint/'));
			if (usesTypeScript) {
				// TypeScript 7 no longer exposes the JavaScript compiler API used by typescript-eslint.
				delete packageManifest.peerDependencies.typescript;
				packageManifest.dependencies ??= {};
				packageManifest.dependencies.typescript = '5.9.3';
			}
			return packageManifest;
		}
	}
};
