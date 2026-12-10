// The Dependencies table's columns: what each cell shows, how it sorts, and the tag a lockfile fact leaves on the name.
import { count, element, link, quantity } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { columnSpecs, directness, ecosystemOf, findingLevels, findingsSort, recordsFact } from './viewer-dependency-rows.js?v=085ae8f45037de7881ce8c4ddb16deeb637219272baf11d18c2cb77dd14ef22d';
import { issueLevels } from './viewer-issue-group.js?v=22a654a27664c17ec660bc181f168308b61aa1b97065b9652e9a16f78fc82f9a';
export const kindNames = { osi: 'OSI-approved', other: 'Other license', unknown: 'Unknown' };
export const sourceNames = {
    registry: 'Registry', git: 'Git', url: 'URL', file: 'File', workspace: 'Workspace',
};
/** A value the lockfile does not record, or an absence, in the table's quiet tone. */
export function quiet(text) {
    return element('span', 'deps-quiet', text);
}
export const notRecorded = () => quiet('Not recorded');
/** A license as plain text, its kind left to its own column; none is "not declared" only where the format records licenses. */
export function licenseValue(item, input) {
    if (!item.license && !input.facts.includes('license'))
        return notRecorded();
    return item.license ? element('span', 'deps-license', item.license) : quiet('Not declared');
}
/** A finding's or an advisory's level as the Issues page names it, in the same chip; a finding's message shows on hover. */
export function levelState(item) {
    const state = element('span', 'fx-state', issueLevels[item.level]);
    state.dataset.state = item.level;
    if (item.message !== undefined)
        state.title = item.message;
    return state;
}
/**
 * The package's findings of both kinds in one cell: the most severe level as the Issues chip and how many there are; the
 * side panel lists them by kind. Empty where it has none. A package with advisories leads to them in the Advisories
 * view, where the page offers it.
 */
export function findingsValue(row, advisoriesLink) {
    const levels = findingLevels(row);
    const cell = advisoriesLink !== undefined && row.advisories.length ? link(advisoriesLink, '', 'deps-finding-cell')
        : element('span', 'deps-finding-cell');
    if (!levels.length)
        return cell;
    const advisories = row.advisories.length;
    const parts = [...advisories ? [`${count(advisories)} ${advisories === 1 ? 'advisory' : 'advisories'}`] : [],
        ...row.findings.length ? [quantity(row.findings.length, 'legal finding')] : []];
    cell.title = parts.join(', ');
    cell.append(levelState({ level: levels[0] }), element('span', 'deps-finding-count', count(levels.length)));
    return cell;
}
/** A package's labels; a package without one leaves the cell empty, "no label" names only the filter's option. */
export function groupsValue(item) {
    return element('span', 'deps-groups-cell', item.groups.join(', '));
}
/** Direct, the direct dependency that brings the package in, or why neither is known. */
export function directValue(row) {
    const known = directness(row);
    if (known.kind === 'direct')
        return element('span', '', 'Direct');
    if (known.kind === 'indirect')
        return element('span', '', 'Indirect');
    if (known.kind === 'unrecorded')
        return notRecorded();
    // The direct dependency's name can be long; the cell keeps its width and the full name stays on hover.
    const via = element('span', 'deps-via', 'via ');
    via.title = `via ${known.through}`;
    via.append(element('code', '', known.through));
    return via;
}
/** A yes-or-no fact of the lockfile, where its format records it. */
function flag(input, fact, value) {
    return recordsFact(input, fact) ? element('span', '', value ? 'Yes' : 'No') : notRecorded();
}
export function checksumValue(item) {
    return item.hasIntegrity === undefined ? notRecorded() : element('span', '', item.hasIntegrity ? 'Recorded' : 'None');
}
export function sourceValue(item) {
    return item.source ? element('span', '', sourceNames[item.source]) : notRecorded();
}
const directOrder = { direct: '0', via: '1', indirect: '2', unrecorded: '3' };
const cells = {
    version: { cell: ({ item }) => item.version ? element('span', 'deps-version', item.version) : notRecorded(), sort: ({ item }) => item.version ?? '' },
    groups: { cell: ({ item }) => groupsValue(item), sort: ({ item }) => item.groups.join(', ') },
    lockfile: { cell: ({ input }) => element('span', 'deps-lockfile', input.path), sort: ({ input }) => input.path },
    ecosystem: { cell: ({ input }) => { const name = ecosystemOf(input); return name ? element('span', '', name) : notRecorded(); },
        sort: ({ input }) => ecosystemOf(input) ?? '' },
    direct: { cell: directValue, sort: row => { const known = directness(row); return directOrder[known.kind] + ('through' in known ? known.through : ''); } },
    license: { cell: ({ item, input }) => licenseValue(item, input), sort: ({ item }) => item.license ?? '' },
    kind: { cell: ({ item }) => element('span', '', kindNames[item.licenseKind]), sort: ({ item }) => kindNames[item.licenseKind] },
    source: { cell: ({ item }) => sourceValue(item), sort: ({ item }) => item.source ? sourceNames[item.source] : '',
        tag: ({ item }) => item.source && item.source !== 'registry' ? sourceNames[item.source] : undefined },
    // A missing checksum is routine in some formats (Composer archives rarely carry one), so it stays in its column and
    // the totals rather than tagging most names.
    checksum: { cell: ({ item }) => checksumValue(item), sort: ({ item }) => String(item.hasIntegrity ?? '') },
    scripts: { cell: ({ item, input }) => flag(input, 'installScripts', item.installScripts), sort: ({ item }) => Number(item.installScripts === true),
        tag: ({ item }) => item.installScripts ? 'Install script' : undefined },
    deprecated: { cell: ({ item, input }) => flag(input, 'deprecated', item.deprecated), sort: ({ item }) => item.deprecated ?? '',
        tag: ({ item }) => item.deprecated === undefined ? undefined : 'Deprecated' },
    line: { cell: ({ item }) => element('span', 'deps-version', count(item.line)), sort: ({ item }) => item.line, numeric: true },
    findings: { cell: findingsValue, sort: findingsSort },
};
/**
 * The columns after the package, each with its cell, its sort and its tag; where the page offers its Advisories view,
 * a package's findings lead to its advisories there.
 */
export function dependencyColumns(inputs, advisoriesLink) {
    return columnSpecs(inputs).map(spec => ({ ...spec, ...cells[spec.id],
        ...spec.id === 'findings' && advisoriesLink ? { cell: (row) => findingsValue(row, advisoriesLink(row)) } : {} }));
}
