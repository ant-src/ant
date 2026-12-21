import { dependenciesSchema, dependencyAssetSchema, dependencyFacts, localLicensesDependenciesSchema } from './inspection-details-model.js?v=b83d155b113c83562f63ca34f8dd3f642432a8ce2133e153554e38b976dda831';
const sources = ['registry', 'git', 'url', 'file', 'workspace'];
const licenseKinds = ['osi', 'other', 'unknown'];
const formats = ['cyclonedx', 'spdx'];
const advisoryLevels = ['critical', 'high', 'medium', 'low', 'unknown'];
const escapes = { '\\': '\\', t: '\t', n: '\n', r: '\r' };
const quoted = { '\\': '\\\\', '\t': '\\t', '\n': '\\n', '\r': '\\r' };
const flags = {
    directRecorded: 1, direct: 2, hasIntegrity: 4, installScripts: 8, deprecated: 16,
    noIntegrity: 32, noInstallScripts: 64, overlongLicense: 128, emptyVersion: 256,
    goModuleLicense: 512, packageDeclaration: 1024, packageFingerprint: 2048,
};
const licenseSources = [
    [flags.goModuleLicense, 'go-module-cache'],
    [flags.packageDeclaration, 'package-store-declaration'],
    [flags.packageFingerprint, 'package-store-fingerprint'],
];
const provenanceMask = flags.goModuleLicense | flags.packageDeclaration | flags.packageFingerprint;
const allFlags = Object.values(flags).reduce((bits, flag) => bits | flag, 0);
/** Each flag a package sets when its test holds. */
const packageBits = [
    [flags.directRecorded, item => item.direct !== undefined],
    [flags.direct, item => item.direct],
    [flags.hasIntegrity, item => item.hasIntegrity],
    [flags.noIntegrity, item => item.hasIntegrity !== undefined && !item.hasIntegrity],
    [flags.installScripts, item => item.installScripts],
    [flags.noInstallScripts, item => item.installScripts !== undefined && !item.installScripts],
    [flags.deprecated, item => item.deprecated !== undefined],
    [flags.overlongLicense, item => item.overlongLicense],
    [flags.emptyVersion, item => item.version === ''],
    ...licenseSources.map(([flag, source]) => [flag, (item) => item.licenseSource === source]),
];
/** Masked flag values no package records: `direct` without its record, or both sides of one state. */
const conflicts = [
    [flags.direct | flags.directRecorded, flags.direct],
    [flags.hasIntegrity | flags.noIntegrity, flags.hasIntegrity | flags.noIntegrity],
    [flags.installScripts | flags.noInstallScripts, flags.installScripts | flags.noInstallScripts],
];
function row(...fields) {
    return fields.map(value => String(value ?? '').replace(/[\\\t\n\r]/g, key => quoted[key])).join('\t');
}
function section(name, rows) {
    return [row(name, rows.length), ...rows];
}
function compare(left, right) {
    return Number(left > right) - Number(left < right);
}
function compareOptional(left, right) {
    return compare(left ?? '', right ?? '');
}
function table(values) {
    const entries = [...new Set(values.filter((value) => value !== undefined))].sort(compare);
    const indexes = new Map(entries.map((value, index) => [value, index]));
    return { entries, index: (value) => indexes.get(value) };
}
/** The fields whose value is defined, in their order. */
function known(fields) {
    return Object.fromEntries(Object.entries(fields).filter(([, value]) => value !== undefined));
}
function packageFlags(item) {
    return packageBits.reduce((bits, [flag, test]) => test(item) ? bits | flag : bits, 0) || undefined;
}
function byPackage(left, right) {
    return compare(left.name, right.name) || compareOptional(left.version, right.version) || left.line - right.line
        || compareOptional(left.id, right.id);
}
function sourceKey(item) {
    return item.source === undefined ? undefined : row(item.source);
}
function groupKey(item) {
    return item.groups.length ? row(...item.groups) : undefined;
}
function licenseKey(item) {
    return item.license === undefined ? undefined : row(item.license, item.licenseKind);
}
function encodeGraph(graph, packages) {
    if (graph === undefined)
        return section('graph', []);
    const nodes = new Map(graph.roots.map((id, index) => [id, -index - 1]));
    packages.forEach(({ id }, index) => { if (id !== undefined)
        nodes.set(id, index); });
    return [
        ...section('graph', [row(graph.format, graph.ecosystem)]),
        ...section('roots', graph.roots.map(id => row(id))),
        ...section('edges', graph.edges.map(({ from, to }) => row(nodes.get(from), nodes.get(to)))),
    ];
}
function encodeInput(input) {
    const packages = [...input.packages].sort(byPackage);
    const kinds = table(packages.map(sourceKey));
    const groups = table(packages.map(groupKey));
    const licenses = table(packages.map(licenseKey));
    const { osi, other, unknown } = input.licenseKinds;
    const advisoryLinks = packages.flatMap(({ advisories }, index) => advisories?.length ? [row(index, ...advisories)] : []);
    return [
        ...section('input', [row(input.path, input.ecosystem, input.format, input.unverified ? 1 : undefined, osi, other, unknown)]),
        ...section('facts', input.facts.map(fact => row(fact))),
        ...section('sources', kinds.entries),
        ...section('groups', groups.entries),
        ...section('licenses', licenses.entries),
        ...section('losses', table(input.lockfile?.losses.map(loss => row(loss)) ?? []).entries),
        ...section('group-counts', input.groups.map(({ name, count }) => row(name, count))),
        ...section('packages', packages.map(item => row(item.name, item.version, kinds.index(sourceKey(item)), groups.index(groupKey(item)), licenses.index(licenseKey(item)), packageFlags(item), item.line, item.endLine - item.line + 1))),
        ...section('extras', packages.flatMap(({ id, deprecated }, index) => id !== undefined || deprecated !== undefined ? [row(index, id, deprecated)] : [])),
        ...encodeGraph(input.lockfile, packages),
        ...(advisoryLinks.length ? section('advisory-links', advisoryLinks) : []),
    ];
}
/** Canonical UTF-8 text. Commit identity lives in the inspection that points to these bytes. */
export function encodeDependencyAsset(asset) {
    const advisories = asset.advisories === undefined ? [] : section('advisories', asset.advisories.map(item => row(item.id, item.alias, item.level, item.cvss === undefined ? '' : item.cvss.toFixed(1), item.summary, item.url, ...item.fixed)));
    return [dependencyAssetSchema(asset.inputs), ...advisories, row('inputs', asset.inputs.length), ...asset.inputs.flatMap(encodeInput), ''].join('\n');
}
function invalid(field) {
    throw new Error('Invalid dependency asset ' + field);
}
function number(value, field, signed = false) {
    const pattern = signed ? /^-?[1-9]\d*$|^0$/ : /^(0|[1-9]\d*)$/;
    const parsed = Number(value);
    if (!pattern.test(value) || !Number.isSafeInteger(parsed))
        invalid(field);
    return parsed;
}
function required(value, field) {
    if (value === '')
        invalid(field);
    return value;
}
function choice(value, options, field) {
    const result = options.find(item => item === value);
    if (result === undefined)
        invalid(field);
    return result;
}
/** Counts bound allocation before rows are decoded. An ordinary value cannot terminate a section. */
class TableReader {
    position = 1;
    lines;
    schema;
    constructor(text) {
        if (!text.endsWith('\n') || text.includes('\r'))
            invalid('line endings');
        this.lines = text.slice(0, -1).split('\n');
        const schema = this.lines[0];
        if (schema !== dependenciesSchema && schema !== localLicensesDependenciesSchema)
            invalid('schema');
        this.schema = schema;
    }
    count(name) {
        const [label, value] = this.line(2);
        if (label !== name)
            invalid('section ' + name);
        const count = number(value, name);
        if (count > this.lines.length - this.position)
            invalid('count for ' + name);
        return count;
    }
    line(fields) {
        const raw = this.lines[this.position++];
        if (raw === undefined)
            invalid('row');
        const parts = raw.split('\t');
        if (fields !== undefined && parts.length !== fields)
            invalid('row width');
        return parts.map(part => part.replace(/\\(.)|\\$/g, (_, code) => {
            if (code === undefined || !Object.hasOwn(escapes, code))
                invalid('escape');
            return escapes[code];
        }));
    }
    rows(name, read) {
        return Array.from({ length: this.count(name) }, read);
    }
    has(name) {
        return this.lines[this.position]?.startsWith(name + '\t') === true;
    }
    end() {
        if (this.position !== this.lines.length)
            invalid('trailing content');
    }
}
function reference(index, table, field) {
    if (index === '')
        return undefined;
    const value = table[number(index, field)];
    if (value === undefined)
        invalid(field);
    return value;
}
function optionalFlag(bits, yes, no) {
    if ((bits & yes) !== 0)
        return true;
    return (bits & no) !== 0 ? false : undefined;
}
function decodeFlags(state, version, schema) {
    const bits = state === '' ? 0 : number(state, 'flags');
    const emptyVersion = (bits & flags.emptyVersion) !== 0;
    const provenance = bits & provenanceMask;
    if (bits > allFlags || conflicts.some(([mask, value]) => (bits & mask) === value) || (emptyVersion && version !== '')
        || (provenance & (provenance - 1)) !== 0 || schema === dependenciesSchema && provenance > flags.goModuleLicense)
        invalid('flags');
    return bits;
}
function lineRange(start, length) {
    const line = number(start, 'line');
    const count = number(length, 'line count');
    const endLine = line + count - 1;
    if (!line || !count || !Number.isSafeInteger(endLine))
        invalid('line range');
    return [line, endLine];
}
function packageStates(bits) {
    return known({
        direct: bits & flags.directRecorded ? Boolean(bits & flags.direct) : undefined,
        hasIntegrity: optionalFlag(bits, flags.hasIntegrity, flags.noIntegrity),
        installScripts: optionalFlag(bits, flags.installScripts, flags.noInstallScripts),
        overlongLicense: bits & flags.overlongLicense ? true : undefined,
        licenseSource: licenseSources.find(([flag]) => (bits & flag) !== 0)?.[1],
    });
}
function decodePackage(reader, tables) {
    const [name, version, sourceIndex, groupIndex, licenseIndex, state, start, length] = reader.line(8);
    const bits = decodeFlags(state, version, reader.schema);
    const [line, endLine] = lineRange(start, length);
    const source = reference(sourceIndex, tables.sources, 'source index');
    const groups = reference(groupIndex, tables.groups, 'group-set index') ?? [];
    const license = reference(licenseIndex, tables.licenses, 'license index');
    return { deprecated: Boolean(bits & flags.deprecated), item: {
            name: required(name, 'name'), ...known({ version: version || bits & flags.emptyVersion ? version : undefined, source }),
            groups, ...known({ license: license?.license }), licenseKind: license?.kind ?? 'unknown',
            ...packageStates(bits), line, endLine,
        } };
}
function decodeGraph(reader, packages, losses) {
    const count = reader.count('graph');
    if (count === 0 && losses.length === 0)
        return undefined;
    if (count !== 1)
        invalid('graph');
    const [format, ecosystem] = reader.line(2);
    const roots = reader.rows('roots', () => required(reader.line(1)[0], 'root'));
    const node = (value) => {
        const index = number(value, 'edge endpoint', true);
        const id = index < 0 ? roots[-index - 1] : packages[index]?.id;
        return id ?? invalid('edge endpoint');
    };
    const edges = reader.rows('edges', () => {
        const [from, to] = reader.line(2);
        return { from: node(from), to: node(to) };
    });
    return { format: required(format, 'graph format'), ecosystem: required(ecosystem, 'graph ecosystem'), roots, edges, losses };
}
/** Package ids and deprecation messages, keyed by package position. */
function decodeExtras(reader, rows) {
    const extras = new Map();
    for (const fields of reader.rows('extras', () => reader.line(3)))
        decodeExtra(fields, rows, extras);
    return extras;
}
function decodeExtra([position, id, deprecated], rows, extras) {
    const index = number(position, 'package index');
    const deprecates = rows[index]?.deprecated;
    // Only a deprecated package carries a message, and an extra row without one names an id.
    if (deprecates === undefined || extras.has(index) || (!deprecates && (deprecated || !id)))
        invalid('package extras');
    extras.set(index, known({ id: id || undefined, deprecated: deprecates ? deprecated : undefined }));
}
function decodePackages(reader, tables) {
    const rows = reader.rows('packages', () => decodePackage(reader, tables));
    const extras = decodeExtras(reader, rows);
    return rows.map(({ item, deprecated }, index) => {
        const extra = extras.get(index);
        if (deprecated && extra === undefined)
            invalid('deprecation message');
        return extra === undefined ? item : { ...item, ...extra };
    });
}
function decodeAdvisoryLinks(reader, packages, advisoryCount) {
    const seen = new Set();
    for (const [position, ...refs] of reader.rows('advisory-links', () => reader.line())) {
        const index = number(position ?? '', 'advisory package position');
        const item = packages[index];
        const advisories = refs.map(value => number(value, 'advisory position'));
        if (!item || seen.has(index) || !validLinks(advisories, advisoryCount))
            invalid('advisory links');
        seen.add(index);
        packages[index] = { ...item, advisories };
    }
}
function validLinks(advisories, advisoryCount) {
    return advisories.length > 0 && advisories.every(value => value < advisoryCount) && new Set(advisories).size === advisories.length;
}
function decodeInput(reader, advisoryCount) {
    if (reader.count('input') !== 1)
        invalid('input count');
    const [path, ecosystem, kind, unverified, osi, other, unknown] = reader.line(7);
    if (unverified !== '' && unverified !== '1')
        invalid('input verification');
    const format = kind === '' ? undefined : choice(kind, formats, 'import format');
    const facts = reader.rows('facts', () => choice(reader.line(1)[0], dependencyFacts, 'recorded fact'));
    if (new Set(facts).size !== facts.length)
        invalid('recorded facts');
    const sourceTable = reader.rows('sources', () => choice(reader.line(1)[0], sources, 'source kind'));
    const groups = reader.rows('groups', () => reader.line().map(value => required(value, 'group')));
    const licenses = reader.rows('licenses', () => {
        const [license, kind] = reader.line(2);
        return { license: license, kind: choice(kind, licenseKinds, 'license kind') };
    });
    const losses = reader.rows('losses', () => required(reader.line(1)[0], 'loss'));
    const groupCounts = reader.rows('group-counts', () => {
        const [name, count] = reader.line(2);
        return { name: required(name, 'group'), count: number(count, 'group count') };
    });
    const packages = decodePackages(reader, { sources: sourceTable, groups, licenses });
    const counts = { osi: number(osi, 'license count'), other: number(other, 'license count'), unknown: number(unknown, 'license count') };
    if (counts.osi + counts.other + counts.unknown !== packages.length || groupCounts.some(({ count }) => count > packages.length))
        invalid('input counts');
    const lockfile = decodeGraph(reader, packages, losses);
    if (reader.has('advisory-links'))
        decodeAdvisoryLinks(reader, packages, advisoryCount);
    return { path: required(path, 'input path'), ecosystem: required(ecosystem, 'ecosystem'),
        ...known({ format, unverified: unverified ? true : undefined }),
        packages, groups: groupCounts, licenseKinds: counts, facts, ...known({ lockfile }) };
}
function validScore(score) {
    return !score || (/^(?:10|\d)\.\d$/.test(score) && Number(score) <= 10);
}
function decodeAdvisory(reader) {
    const [id, alias, level, score, summary, url, ...fixed] = reader.line();
    // A row too short to hold an alias and a score has no url either.
    if (!id || !level || !summary || !url?.startsWith('https://'))
        invalid('advisory row');
    if (!validScore(score) || fixed.some(version => !version))
        invalid('advisory row');
    return { id, ...known({ alias: alias || undefined }), level: choice(level, advisoryLevels, 'advisory level'),
        ...known({ cvss: score ? Number(score) : undefined }), summary, url, fixed };
}
/** Decodes the public table into the same package and graph model used by the viewer. */
export function decodeDependencyAsset(text) {
    const reader = new TableReader(text);
    const advisories = reader.has('advisories') ? reader.rows('advisories', () => decodeAdvisory(reader)) : undefined;
    const inputs = reader.rows('inputs', () => decodeInput(reader, advisories?.length ?? 0));
    reader.end();
    return { schema: reader.schema, inputs, ...known({ advisories }) };
}
