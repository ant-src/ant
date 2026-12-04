export const dependenciesSchema = 'urn:repometry:schema:viewer-dependencies:2';
export const localLicensesDependenciesSchema = 'urn:repometry:schema:viewer-dependencies:3';
export function dependencyAssetSchema(inputs) {
    return inputs.some(({ packages }) => packages.some(({ licenseSource }) => licenseSource === 'package-store-declaration' || licenseSource === 'package-store-fingerprint'))
        ? localLicensesDependenciesSchema : dependenciesSchema;
}
export const dependencyFacts = ['direct', 'integrity', 'installScripts', 'deprecated', 'edges', 'license'];
