// The dependency inventory: counts from the summary for the Overview, and each inspection's packages on demand. Only
// this module knows how the package list is encoded; every page reads the decoded shape below.
import { decodeDependencyAsset } from './dependency-table.js?v=6f24ff662ea82e2098f02eb47da387259134e0ee9d124c12b2e226a4692dff7e';
/** The counts the summary keeps for a commit; absent where the inspection has no lockfile or SBOM. */
export function dependencyCounts(report) {
    return report.dependencies;
}
const assets = new Map();
const loaded = new Map();
/** An inventory already here, so a page drawn again shows it at once instead of a loading line. */
export function loadedDependencies(path) {
    return loaded.get(path);
}
/** A relative path inside the report, as the inspection names it; anything else is not fetched. */
function local(path) {
    return path !== '' && !path.startsWith('/') && !/^[a-z][a-z\d+.-]*:/i.test(path) && !path.split('/').includes('..');
}
/**
 * The asset's text as the decoded shape; a table that does not decode reads as no inventory. A yes-or-no flag a
 * package leaves out becomes "no" where its lockfile lists the fact, so it stays absent only where it is not recorded.
 */
function decode(text) {
    let asset;
    try {
        asset = decodeDependencyAsset(text);
    }
    catch {
        return null;
    }
    const inputs = asset.inputs;
    return { ...asset.advisories ? { advisories: asset.advisories } : {}, inputs: inputs.map(input => {
            const listed = (fact) => input.facts.includes(fact);
            const defaults = { ...listed('direct') ? { direct: false } : {}, ...listed('integrity') ? { hasIntegrity: false } : {},
                ...listed('installScripts') ? { installScripts: false } : {} };
            return Object.keys(defaults).length ? { ...input, packages: input.packages.map(item => ({ ...defaults, ...item })) } : input;
        }) };
}
async function readInventory(path) {
    try {
        const response = await fetch(`./${path}`);
        return response.ok ? decode(await response.text()) : null;
    }
    catch {
        return null;
    }
}
/**
 * The packages of an inspection, by the path its details name, which is taken as it is. Commits with the same
 * lockfiles share one file, so each path is fetched once; a failed fetch is forgotten, and the next visit tries again.
 */
export function loadDependencies(path) {
    const known = assets.get(path);
    if (known)
        return known;
    if (!local(path))
        return Promise.resolve(null);
    const request = readInventory(path).then(inventory => {
        if (inventory)
            loaded.set(path, inventory);
        else
            assets.delete(path);
        return inventory;
    });
    assets.set(path, request);
    return request;
}
