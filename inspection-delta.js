import { applyInspectionChanges } from './inspection-changes.js?v=f46b0951366e8e6576da46806bd6e9ec02cb12cf0db526696d3547c2faaab1ca';
import { packJson } from './compact-json.js?v=24eb9d730f40d1071a5aba9bce38160c079d815ae01e693ef3ba64d80f515bd4';
import { InspectionPaths, inspectionPathIndex, inspectionPathRoute } from './inspection-path-index.js?v=21d660392cba7b6bf93b6a42ba8e607c4f63753f47bc84b9b25ecfd7ae6f987c';
import { inspectionRecords, isInspectionRecord, restoreInspection } from './inspection-records.js?v=82c01ba5d7f77d39eed159d616f9ffeb97b672f08ec46eff20c238bae43d1380';
import { inspectionSectionsRoute, readInspectionSections } from './inspection-sections.js?v=008a0c406b1027e267643f2b0995458da2fa60a6a685d9cb7cef67fa7935ce0e';
import { inspectionStringsRoute, readInspectionStrings, unpackInspectionJson } from './inspection-strings.js?v=82c2115fba39abe4347eaf9739d79d1e236a62d76cf46b6cce28e58cc3fc1579';
export const inspectionDeltaSchema = 'urn:repometry:schema:viewer-inspection:4';
const directoryDeltaSchema = 'urn:repometry:schema:viewer-inspection:3';
const wholePathDeltaSchema = 'urn:repometry:schema:viewer-inspection:2';
const schemas = [wholePathDeltaSchema, directoryDeltaSchema, inspectionDeltaSchema];
export const maxInspectionLinks = 16;
const inspectionRoute = /^(details|inspection)\/([a-f0-9]{40}|[a-f0-9]{64})-[a-f0-9]{64}\.json$/;
export function inspectionFile(sha, index, set, change) {
    return JSON.stringify(packJson({ schema: inspectionDeltaSchema, sha, index, ...change, set })) + '\n';
}
export function localInspectionFile(asset) {
    const index = inspectionPathIndex([asset]);
    return inspectionFile(asset.sha, index, inspectionRecords(asset, new InspectionPaths(index)));
}
function parseFile(path, file) {
    const route = inspectionRoute.exec(path);
    if (!route || !isInspectionRecord(file) || file.sha !== route[2]
        || typeof file.sha !== 'string' || typeof file.index !== 'string' || !isInspectionRecord(file.set)) {
        throw new Error('Invalid inspection asset');
    }
    const { sha, index, set, chain, drop } = file;
    const schema = schemas.find(schema => schema === file.schema);
    if (schema === undefined)
        throw new Error('Invalid inspection schema');
    if (route[1] === 'details' && !inspectionPathRoute.test(index))
        throw new Error('Invalid inspection index reference');
    if (chain === undefined && drop === undefined)
        return { sha, index, set, schema };
    if (route[1] !== 'details' || !Array.isArray(chain) || chain.length === 0 || chain.length > maxInspectionLinks
        || !chain.every(link => typeof link === 'string' && link.startsWith('details/') && inspectionRoute.test(link))
        || !Array.isArray(drop) || !drop.every(key => typeof key === 'string') || new Set(drop).size !== drop.length) {
        throw new Error('Invalid inspection change');
    }
    if (new Set([path, ...chain]).size !== chain.length + 1)
        throw new Error('Circular inspection changes');
    return { sha, index, set, schema, chain, drop };
}
/** A cache per report session shares fetches and leaves failed reads retryable. */
function cached(load) {
    const pending = new Map();
    return path => {
        let result = pending.get(path);
        if (result === undefined) {
            result = load(path).catch((error) => {
                pending.delete(path);
                throw error;
            });
            pending.set(path, result);
        }
        return result;
    };
}
export function inspectionDecoder(load) {
    async function read(path) {
        const text = await load(path);
        if (text === undefined)
            throw new Error('Inspection asset is unavailable');
        return text;
    }
    const sharedStrings = cached(async (path) => {
        if (!inspectionStringsRoute.test(path))
            throw new Error('Invalid inspection strings route');
        return readInspectionStrings(await read(path));
    });
    const files = cached(async (path) => {
        if (!inspectionRoute.test(path))
            throw new Error('Invalid inspection route');
        return parseFile(path, await unpackInspectionJson(JSON.parse(await read(path)), sharedStrings));
    });
    const indexes = cached(async (path) => {
        if (!inspectionPathRoute.test(path))
            throw new Error('Invalid inspection index route');
        return new InspectionPaths(await read(path));
    });
    const sharedSections = cached(async (path) => {
        if (!inspectionSectionsRoute.test(path))
            throw new Error('Invalid inspection sections route');
        return readInspectionSections(await read(path));
    });
    return async (path) => {
        const first = await files(path);
        const chain = first.chain ?? [];
        const deriveDirectories = first.schema !== wholePathDeltaSchema;
        const fieldChanges = first.schema === inspectionDeltaSchema;
        const ownSections = deriveDirectories && chain.length === 0 && typeof first.set.sections === 'string'
            ? sharedSections(first.set.sections) : undefined;
        const [paths, ancestors, frameSections] = await Promise.all([
            path.startsWith('inspection/') ? new InspectionPaths(first.index) : indexes(first.index),
            Promise.all(chain.map(files)),
            ownSections,
        ]);
        for (const [position, ancestor] of ancestors.entries()) {
            if (ancestor.index !== first.index || ancestor.schema !== first.schema)
                throw new Error('Inspection index changed within a chain');
            const prefix = ancestor.chain ?? [];
            if (prefix.length !== position || prefix.some((link, index) => link !== chain[index])) {
                throw new Error('Inconsistent inspection change chain');
            }
        }
        const records = Object.create(null);
        for (const next of [...ancestors, first])
            applyInspectionChanges(records, next.set, next.drop, fieldChanges && next.chain !== undefined);
        if (deriveDirectories && records.sections !== undefined) {
            if (typeof records.sections !== 'string')
                throw new Error('Invalid inspection sections reference');
            const shared = frameSections ?? await sharedSections(records.sections);
            for (const [key, value] of Object.entries(shared)) {
                if (Object.hasOwn(records, key))
                    throw new Error('Duplicate inspection section');
                records[key] = value;
            }
        }
        return restoreInspection(first.sha, records, paths, deriveDirectories, fieldChanges);
    };
}
