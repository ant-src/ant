import { compactInspectionCoverage, restoreInspectionCoverage } from './inspection-coverage.js?v=01c5e82fa732838aa023a20fa67dc903f67cfa001447623a287a0d98fd42547a';
import { inspectionHotspots } from './inspection-hotspots.js?v=7fb88eee32117a1e42e0f9057664e2de7b9e7a37f45d21b0d291ca06c2bca11b';
import { reconstructDirectories } from './directory-metrics.js?v=fc45b67ed9d9fac10873ef63715ebf305ded0117ec1ee1e0d05624bb79b87e0f';
import { compareInspectionPaths } from './inspection-path-index.js?v=21d660392cba7b6bf93b6a42ba8e607c4f63753f47bc84b9b25ecfd7ae6f987c';
export function isInspectionRecord(value) {
    return typeof value === 'object' && value !== null && !Array.isArray(value);
}
export function isInspectionPathKey(key) {
    return /^(?:-1|0|[1-9][0-9]*)$/.test(key);
}
export function orderInspectionFunctions(left, right) {
    return right.complexity - left.complexity || compareInspectionPaths(left.path, right.path) || (left.line ?? 0) - (right.line ?? 0);
}
export function inspectionRecords({ context, inspection }, paths) {
    const { metrics, functions, findings, diagnostics, licenseInputs, components, lineCoverage, ...rest } = inspection;
    const { files, directories, hotspots: _, ...metricSections } = metrics;
    const records = {};
    for (const [name, value] of Object.entries(metricSections))
        if (value !== undefined)
            records['metrics.' + name] = value;
    for (const [name, value] of Object.entries(rest))
        if (value !== undefined)
            records['inspection.' + name] = value;
    if (context !== undefined)
        records.context = context;
    records['inspection.diagnostics'] = diagnostics.map(({ path, ...row }) => path === undefined ? row : { ...row, path: paths.id(path) });
    if (licenseInputs !== undefined)
        records['inspection.licenseInputs'] = licenseInputs.map(({ path, ...row }) => ({ ...row, path: paths.id(path) }));
    if (components !== undefined)
        records['inspection.components'] = components.map(({ component, paths: members }) => ({ component, paths: members.map(path => paths.id(path)) }));
    if (lineCoverage !== undefined)
        records.coverage = true;
    function at(position) {
        const stored = records[position];
        if (stored !== undefined)
            return stored;
        const row = {};
        records[position] = row;
        return row;
    }
    for (const { path, ...row } of files)
        at(paths.id(path)).m = row;
    const derived = reconstructDirectories(files, metrics.catalog);
    for (const { path, ...row } of directories) {
        const difference = directoryDifference(row, derived.get(path));
        if (difference)
            at(paths.id(path, true)).d = difference;
    }
    for (const { path, name, line, complexity } of functions)
        (at(paths.id(path)).f ??= []).push([name, line, complexity]);
    for (const [path, value] of Object.entries(lineCoverage ?? {}))
        at(paths.id(path)).c = compactInspectionCoverage(value);
    if (findings !== undefined) {
        const runs = [];
        for (const { path, related, ...row } of findings) {
            const position = path === undefined ? -1 : paths.id(path);
            const locations = related?.map(({ path, ...location }) => ({ ...location, path: paths.id(path) }));
            (at(position).x ??= []).push({ ...row, ...(locations === undefined ? {} : { related: locations }) });
            const last = runs.at(-1);
            if (last?.[0] === position)
                last[1]++;
            else
                runs.push([position, 1]);
        }
        records.findings = runs;
    }
    return records;
}
function directoryDifference(row, derived) {
    if (!derived)
        return { values: row };
    const { path: _, ...expected } = derived;
    const values = Object.fromEntries(Object.entries(row).filter(([key, value]) => JSON.stringify(value) !== JSON.stringify(expected[key])));
    const removed = Object.keys(expected).filter(key => !Object.hasOwn(row, key));
    return Object.keys(values).length || removed.length ? { values, ...(removed.length ? { removed } : {}) } : undefined;
}
export function restoreInspection(sha, records, paths, derive, compactCoverage) {
    const files = [];
    const directories = [];
    const updates = new Map();
    const functions = [];
    const coverage = [];
    const findings = new Map();
    const metricSections = [];
    const inspectionSections = [];
    for (const [key, value] of Object.entries(records)) {
        if (key.startsWith('metrics.'))
            metricSections.push([key.slice('metrics.'.length), value]);
        else if (key.startsWith('inspection.'))
            inspectionSections.push([key.slice('inspection.'.length), value]);
        else if (isInspectionPathKey(key)) {
            if (!isInspectionRecord(value))
                throw new Error('Invalid inspection path record');
            const position = Number(key);
            const row = value;
            if (row.d !== undefined) {
                const path = paths.path(position, true);
                if (derive)
                    updates.set(path, directoryOverride(row.d));
                else
                    directories.push({ ...row.d, path });
            }
            if (row.m !== undefined)
                files.push({ ...row.m, path: paths.path(position) });
            if (row.f !== undefined) {
                const path = paths.path(position);
                for (const [name, line, complexity] of row.f)
                    functions.push({ path, name, line, complexity });
            }
            if (row.x !== undefined)
                findings.set(position, row.x);
            if (row.c !== undefined)
                coverage.push([paths.path(position), compactCoverage ? restoreInspectionCoverage(row.c) : row.c]);
        }
    }
    files.sort((left, right) => compareInspectionPaths(left.path, right.path));
    if (derive) {
        const catalog = records['metrics.catalog'];
        for (const row of restoreDirectories(files, catalog, updates))
            directories.push(row);
    }
    directories.sort((left, right) => compareInspectionPaths(left.path, right.path));
    functions.sort(orderInspectionFunctions);
    const sections = Object.fromEntries(inspectionSections);
    const metrics = { ...Object.fromEntries(metricSections), files, directories, hotspots: inspectionHotspots(files) };
    const inspection = { ...sections, metrics, functions,
        diagnostics: restoreDiagnostics(sections.diagnostics, paths),
        ...(sections.licenseInputs === undefined ? {} : { licenseInputs: sections.licenseInputs.map(row => ({ ...row, path: paths.path(row.path) })) }),
        ...(sections.components === undefined ? {} : { components: sections.components.map(row => restoreComponent(row, paths)) }),
        ...(records.coverage === true ? { lineCoverage: Object.fromEntries(coverage) } : {}),
        ...(records.findings === undefined ? {} : { findings: restoreFindings(records.findings, findings, paths) }),
    };
    return { schema: 'urn:repometry:schema:viewer-inspection:1', sha,
        ...(records.context === undefined ? {} : { context: records.context }), inspection };
}
function directoryOverride(value) {
    if (!isInspectionRecord(value) || !isInspectionRecord(value.values)
        || (value.removed !== undefined && (!Array.isArray(value.removed) || !value.removed.every(key => typeof key === 'string')))) {
        throw new Error('Invalid inspection directory override');
    }
    return value;
}
function restoreDirectories(files, catalog, updates) {
    const directories = reconstructDirectories(files, catalog);
    for (const [path, { values, removed }] of updates) {
        const combined = { ...directories.get(path), ...values, path };
        for (const key of removed ?? [])
            Reflect.deleteProperty(combined, key);
        directories.set(path, combined);
    }
    return [...directories.values()];
}
function restoreDiagnostics(rows, paths) {
    if (!Array.isArray(rows))
        throw new Error('Invalid inspection diagnostics');
    return rows.map(({ path, ...row }) => path === undefined ? row : { ...row, path: paths.path(path) });
}
function restoreComponent({ component, paths: members }, paths) {
    return { component, paths: members.map(id => paths.path(id)) };
}
function restoreFindings(value, groups, paths) {
    if (!Array.isArray(value))
        throw new Error('Invalid inspection finding order');
    const offsets = new Map();
    const findings = [];
    for (const run of value) {
        if (!Array.isArray(run) || run.length !== 2)
            throw new Error('Invalid inspection finding run');
        const [position, count] = run;
        const rows = groups.get(position);
        const start = offsets.get(position) ?? 0;
        if (rows === undefined || !Number.isSafeInteger(count) || count < 1 || start + count > rows.length) {
            throw new Error('Invalid inspection finding range');
        }
        const path = position === -1 ? undefined : paths.path(position);
        for (const { related, ...row } of rows.slice(start, start + count)) {
            findings.push({ ...row, ...(path === undefined ? {} : { path }),
                ...(related === undefined ? {} : { related: related.map(location => ({ ...location, path: paths.path(location.path) })) }) });
        }
        offsets.set(position, start + count);
    }
    if ([...groups].some(([position, rows]) => offsets.get(position) !== rows.length))
        throw new Error('Incomplete inspection finding order');
    return findings;
}
