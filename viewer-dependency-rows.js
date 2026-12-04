import { chosenLabel } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { collator, contains, quantity, tallied } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { levelOrder } from './viewer-issue-group.js?v=22a654a27664c17ec660bc181f168308b61aa1b97065b9652e9a16f78fc82f9a';
/** What the Groups filter calls a package its package manager gave no label. */
export const unlabelled = 'no label';
/** The input's ecosystem: inputs name it themselves, older assets only inside the lockfile's graph. */
export function ecosystemOf(input) {
    return input.ecosystem ?? input.lockfile?.ecosystem;
}
/** The shortest path from the project to each package, by the lockfile's graph, as package names below the project. */
function chains(input) {
    const graph = input.lockfile;
    if (!graph?.roots.length || !graph.edges.length)
        return () => undefined;
    const names = new Map(input.packages.flatMap(item => item.id === undefined ? [] : [[item.id, item.name]]));
    const children = new Map();
    for (const { from, to } of graph.edges)
        children.set(from, [...children.get(from) ?? [], to]);
    const queue = [...graph.roots];
    const parents = new Map(queue.map(id => [id, undefined]));
    for (let index = 0; index < queue.length; index++) {
        for (const child of children.get(queue[index]) ?? []) {
            if (parents.has(child))
                continue;
            parents.set(child, queue[index]);
            queue.push(child);
        }
    }
    return item => {
        if (item.id === undefined || !parents.has(item.id))
            return undefined;
        const chain = [];
        for (let id = item.id; id !== undefined && names.has(id); id = parents.get(id))
            chain.push(names.get(id));
        return chain.reverse();
    };
}
/** Legal findings by lockfile and package, the way the policy anchors them. */
function findingIndex(findings) {
    const index = new Map();
    for (const finding of findings ?? []) {
        // A finding about the lockfile itself is anchored to the file, not a package.
        if (finding.category !== 'legal' || finding.path === undefined || finding.anchor === undefined || finding.anchor === '(file)')
            continue;
        const key = JSON.stringify([finding.path, finding.anchor]);
        index.set(key, [...index.get(key) ?? [], finding]);
    }
    return index;
}
/** The most severe advisory first, then by label. */
function bySeverity(a, b) {
    return levelOrder[a.level] - levelOrder[b.level] || collator.compare(advisoryLabel(a), advisoryLabel(b));
}
/** What an advisory is called: its alias, as a CVE, where it has one, else its own id. */
export function advisoryLabel(advisory) {
    return advisory.alias ?? advisory.id;
}
/** Every package of every input, with its findings, advisories and chain, ordered by name. */
export function dependencyRows(inventory, findings) {
    const found = findingIndex(findings);
    const known = inventory.advisories ?? [];
    return inventory.inputs.flatMap(input => {
        const chainOf = chains(input);
        return input.packages.map(item => {
            const chain = chainOf(item);
            const advisories = (item.advisories ?? []).map(index => known[index])
                .filter((advisory) => advisory !== undefined).sort(bySeverity);
            return { item, input, findings: found.get(JSON.stringify([input.path, item.name])) ?? [], advisories, ...chain ? { chain } : {} };
        });
    }).sort((a, b) => collator.compare(a.item.name, b.item.name) || collator.compare(a.input.path, b.input.path));
}
/** The most severe of a package's findings: high, then medium, then low. */
export function worstFinding(findings) {
    return findings.reduce((worst, item) => !worst || levelOrder[item.level] < levelOrder[worst.level] ? item : worst, undefined);
}
/** Whether the package has something to act on: a legal finding or a known advisory. */
export function hasFindings(row) {
    return row.findings.length > 0 || row.advisories.length > 0;
}
/** A package's legal findings and advisories by level, most severe first. */
export function findingLevels(row) {
    return [...row.findings.map(finding => finding.level), ...row.advisories.map(advisory => advisory.level)]
        .sort((a, b) => levelOrder[a] - levelOrder[b]);
}
/** The Findings column's order: the most severe finding of either kind first, then the most findings; packages without any last. */
export function findingsSort(row) {
    const levels = findingLevels(row);
    return levels.length ? (levelOrder[levels[0]] + 1) * 100_000 - levels.length : Number.MAX_SAFE_INTEGER;
}
/** Whether the project requires a package itself, and otherwise which direct dependency brings it in, where recorded. */
export function directness(row) {
    if (row.item.direct === true || row.chain?.length === 1)
        return { kind: 'direct' };
    if (row.chain && row.chain.length > 1)
        return { kind: 'via', through: row.chain[0] };
    return { kind: row.item.direct === false ? 'indirect' : 'unrecorded' };
}
/** Whether an input records directness: on its rows, or through a graph from the project. */
export function recordsDirect(input) {
    return input.facts.includes('direct') || input.facts.includes('edges');
}
/** The view switch's segments: Direct only where some lockfile records directness, never offered to ignore the click. */
export function showOptions(inputs) {
    return [['', 'All'], ...inputs.some(recordsDirect) ? [['direct', 'Direct']] : [], ['findings', 'With findings']];
}
const factNames = {
    hasIntegrity: 'integrity', installScripts: 'installScripts', deprecated: 'deprecated',
};
/** Whether the input's format records a fact; where a package comes from is recorded wherever a package names it. */
export function recordsFact(input, fact) {
    return fact === 'source' ? input.packages.some(item => item.source !== undefined) : input.facts.includes(factNames[fact]);
}
/** A group's key in the Groups filter: labels are the package manager's own, so each lockfile keeps its own. */
export function groupKey(path, label) {
    return JSON.stringify([path, label]);
}
function labelsOf(item) {
    return item.groups.length ? item.groups : [''];
}
/** Each input's labels with how many packages carry them, packages without a label first, then the most common. */
export function groupOptions(inputs) {
    return inputs.flatMap(input => [...tallied(input.packages.flatMap(labelsOf))]
        .sort((a, b) => Number(b[0] === '') - Number(a[0] === '') || b[1] - a[1] || collator.compare(a[0], b[0]))
        .map(([label, count]) => ({ key: groupKey(input.path, label), input, label, count })));
}
/**
 * The Groups filter: nothing ticked lets every package through. Ticking narrows that lockfile to the ticked labels,
 * and a package stays while any of its labels is ticked; other lockfiles stay whole.
 */
export function inGroups(chosen) {
    const narrowed = new Set([...chosen].map(key => JSON.parse(key)[0]));
    return row => !narrowed.has(row.input.path) || labelsOf(row.item).some(label => chosen.has(groupKey(row.input.path, label)));
}
/** What the Groups button says: with several lockfiles, labels from one lockfile are named after its ecosystem. */
export function groupsLabel(chosen, several) {
    const names = chosen.map(option => option.label || unlabelled);
    const text = chosenLabel(names, 'All groups', 'groups');
    const from = new Set(chosen.map(option => option.input));
    if (!several || from.size !== 1 || names.length > 2)
        return text;
    const [input] = from;
    return `${ecosystemOf(input) ?? input.path}: ${text}`;
}
/** The rows the view switch, the search (package, version or license) and the Groups filter let through. */
export function filterRows(rows, { show, query, groups }) {
    const text = query.trim().toLowerCase();
    const grouped = inGroups(groups);
    return rows.filter(row => (show !== 'direct' || directness(row).kind === 'direct') && (show !== 'findings' || hasFindings(row))
        && grouped(row) && contains(text, [row.item.name, row.item.version, row.item.license]));
}
/** A package as a link names it: name@version where the lockfile records a version, else the name. */
function packageKey(item) {
    return item.version ? `${item.name}@${item.version}` : item.name;
}
/**
 * The link parts that name one row and no other: its name@version, then its lockfile where another lockfile has the
 * same, then its line where its own lockfile has the same twice, as at different install paths.
 */
export function packageRoute(rows, row) {
    const key = packageKey(row.item);
    const twins = rows.filter(other => other !== row && packageKey(other.item) === key);
    return { package: key, ...twins.some(other => other.input !== row.input) ? { lockfile: row.input.path } : {},
        ...twins.some(other => other.input === row.input) ? { line: row.item.line } : {} };
}
/**
 * The row a link names, read as packageRoute writes it. A link from before versions were part of it names the package
 * alone: the first row of that name, in its lockfile where it gives one.
 */
export function findRow(rows, key, lockfile, line) {
    if (key === undefined)
        return undefined;
    const keyed = rows.filter(row => packageKey(row.item) === key);
    const named = keyed.length ? keyed : rows.filter(row => row.item.name === key);
    const filed = named.filter(row => row.input.path === lockfile);
    const candidates = filed.length ? filed : named;
    return candidates.find(row => row.item.line === line) ?? candidates[0];
}
/**
 * The table's columns after the package, as the Columns menu lists them: a few on by default. The lockfile stays off,
 * since the name's line already names it where there are several. A column no input records is not offered at all:
 * a control that cannot work on this data is not shown. Findings holds legal findings and advisories in one cell and
 * comes first, so a finding never scrolls out of view.
 */
export function columnSpecs(inputs) {
    const fact = (name) => inputs.some(input => recordsFact(input, name));
    const columns = [
        // Findings sits next to the package: however wide the other columns grow, no sideways scroll hides one.
        { id: 'findings', label: 'Findings', on: true },
        { id: 'version', label: 'Version', on: true },
        { id: 'groups', label: 'Groups', on: true },
        { id: 'lockfile', label: 'Lockfile', on: false },
        { id: 'ecosystem', label: 'Ecosystem', on: false },
        { id: 'direct', label: 'Direct', on: true, recorded: inputs.some(recordsDirect) },
        { id: 'license', label: 'License', on: true },
        { id: 'kind', label: 'License kind', on: false },
        { id: 'source', label: 'Source', on: false, recorded: fact('source') },
        { id: 'checksum', label: 'Checksum', on: false, recorded: fact('hasIntegrity') },
        { id: 'scripts', label: 'Install scripts', on: false, recorded: fact('installScripts') },
        { id: 'deprecated', label: 'Deprecated', on: false, recorded: fact('deprecated') },
        { id: 'line', label: 'Lockfile line', on: false },
    ];
    return columns.filter(column => column.recorded !== false).map(({ recorded, ...column }) => column);
}
/** The side panel's totals over the rows in view. */
export function dependencyTotals(rows, inputs) {
    const kinds = { osi: 0, other: 0, unknown: 0 };
    for (const row of rows)
        kinds[row.item.licenseKind]++;
    const tally = (test) => rows.filter(row => test(row.item)).length;
    return {
        packages: rows.length,
        ...inputs.some(recordsDirect) ? { direct: rows.filter(row => directness(row).kind === 'direct').length } : {},
        withFindings: rows.filter(hasFindings).length,
        kinds,
        installScripts: tally(item => item.installScripts === true),
        deprecated: tally(item => item.deprecated !== undefined),
        withoutChecksum: tally(item => item.hasIntegrity === false),
        notFromRegistry: tally(item => item.source !== undefined && item.source !== 'registry'),
    };
}
const checkDay = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' });
/**
 * The totals' line about the advisory check at the commit: when it ran and what it could not check, or that it did not
 * run and why, where the inspection says. Nothing where the inspection records no check; never a count it did not make.
 */
export function advisoryNote(counts) {
    if (counts?.advisoryStatus === 'checked') {
        const time = counts.advisoryCheckedAt === undefined ? Number.NaN : Date.parse(counts.advisoryCheckedAt);
        const unchecked = counts.advisoryUnchecked ?? 0;
        return `Advisories checked${Number.isNaN(time) ? '' : ` on ${checkDay.format(time)}`}${unchecked > 0
            ? `, ${quantity(unchecked, 'package')} not checked` : ''}.`;
    }
    if (counts?.advisoryStatus !== 'not-checked')
        return undefined;
    const reason = counts.advisoryReason?.trim().replace(/\.$/, '');
    return reason ? `Advisories not checked: ${reason}.` : 'Advisories not checked.';
}
