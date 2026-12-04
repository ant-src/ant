// The Dependencies page's side panel: totals over the packages in view, or the details of the package chosen.
import { checksumValue, groupsValue, kindNames, levelState, licenseValue, notRecorded, quiet, sourceValue } from './viewer-dependency-cells.js?v=3352c4756750fda1ddc5f03a6807349b9015b3d1a47d8f8a1cd73b2abe9e3c2e';
import { count, element, externalLink, fact, facts, link, parentPath } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { asidePanel, asideSection } from './viewer-file-aside.js?v=54fdae1920a7c3dd9bf91d9d43c4331872b3c2353098a2a278b9d6290c9ac11a';
import { advisoryLabel, advisoryNote, dependencyTotals, directness, recordsDirect, recordsFact } from './viewer-dependency-rows.js?v=085ae8f45037de7881ce8c4ddb16deeb637219272baf11d18c2cb77dd14ef22d';
import { advisoryTotals } from './viewer-advisory-rows.js?v=8a2b9783f5e0ddb4bab61fea8cca90a71e2dc10e47246be59d8b0073a005abda';
import { issueLevels } from './viewer-issue-group.js?v=22a654a27664c17ec660bc181f168308b61aa1b97065b9652e9a16f78fc82f9a';
import { spokenList } from './viewer-table-cells.js?v=4a9458e7f4baadd8128ac6e66b7eee9d28a0561f4bbad2dd717428fc8731e631';
const licenseSourceLabels = {
    'go-module-cache': 'Identified from the license text in the local Go module cache',
    'package-store-declaration': 'Declared by the locally installed package',
    'package-store-fingerprint': 'Identified from the license file in the locally installed package',
};
/** Where only some lockfiles record a fact, the total says which. */
function recordedIn(inputs, records) {
    const paths = inputs.filter(records).map(input => input.path);
    return paths.length && paths.length < inputs.length ? `Recorded in ${spokenList(paths)} only.` : undefined;
}
/**
 * The totals of the packages in view, with the lockfile facts the inputs record. With findings counts the packages with
 * a legal finding or a known advisory; a line under the totals says whether and when advisories were checked.
 */
export function totalsPanel(rows, inputs, links, counts) {
    const { aside } = asidePanel('Dependency totals', inputs.length === 1 ? inputs[0].path : 'All lockfiles');
    const totals = dependencyTotals(rows, inputs);
    aside.append(facts(fact('Packages', count(totals.packages)), fact('Direct', totals.direct === undefined ? notRecorded() : count(totals.direct), recordedIn(inputs, recordsDirect)), fact('Lockfiles', count(inputs.length)), fact('With findings', count(totals.withFindings))));
    const checked = advisoryNote(counts);
    if (checked)
        aside.append(element('p', 'fx-note deps-advisory-note', checked));
    const legal = element('p', 'fx-aside-links');
    legal.append(link(links({ page: 'overview', area: 'legal' }), 'License details in Legal', 'fx-inline-link'));
    aside.append(asideSection('Licenses', facts(fact('OSI-approved', count(totals.kinds.osi)), fact('Other licenses', count(totals.kinds.other)), fact('Unknown', count(totals.kinds.unknown))), legal));
    // A fact no lockfile here records has no total to show.
    const lockFacts = [['installScripts', 'Install scripts', totals.installScripts], ['deprecated', 'Deprecated', totals.deprecated],
        ['hasIntegrity', 'Without checksum', totals.withoutChecksum], ['source', 'Not from a registry', totals.notFromRegistry]]
        .filter(([name]) => inputs.some(input => recordsFact(input, name)))
        .map(([name, label, total]) => fact(label, count(total), recordedIn(inputs, input => recordsFact(input, name))));
    if (lockFacts.length)
        aside.append(asideSection('Recorded in lockfiles', facts(...lockFacts)));
    return aside;
}
/** The Advisories view's totals over the advisories in view: by level, the packages they affect, and when they were checked. */
export function advisoryTotalsPanel(list, inputs, counts) {
    const { aside } = asidePanel('Advisory totals', inputs.length === 1 ? inputs[0].path : 'All lockfiles');
    const totals = advisoryTotals(list);
    aside.append(facts(fact('Advisories', count(totals.advisories)), fact('Affected packages', count(totals.packages))));
    const checked = advisoryNote(counts);
    if (checked)
        aside.append(element('p', 'fx-note deps-advisory-note', checked));
    const levels = totals.levels.map(([level, amount]) => fact(issueLevels[level], count(amount)));
    if (levels.length)
        aside.append(asideSection('Levels', facts(...levels)));
    return aside;
}
/**
 * The chain from the project down to the package. Without dependency links in this inspection there is no section:
 * the viewer cannot tell a lockfile that lacks them from an inspection made before they were read, so it blames neither.
 */
function chainSection(row) {
    if (!row.input.facts.includes('edges'))
        return [];
    const known = directness(row);
    if (known.kind === 'direct')
        return [asideSection('Chain', element('p', 'fx-note', 'Required by the project itself.'))];
    if (known.kind !== 'via')
        return [];
    const chain = element('ol', 'deps-chain');
    chain.append(element('li', '', 'Project'), ...row.chain.map(name => element('li', '', name)));
    return [asideSection('Chain', chain)];
}
/** The package's advisories, the most severe first: each leads to its own page, with what it says and where it is fixed. */
function advisoriesSection(row) {
    if (!row.advisories.length)
        return [];
    const list = element('ul', 'deps-advisories');
    list.append(...row.advisories.map(advisory => {
        const item = element('li');
        const head = element('div', 'deps-advisory-head');
        head.append(externalLink(advisory.url, advisoryLabel(advisory), 'deps-advisory-link'), levelState(advisory));
        item.append(head);
        if (advisory.summary)
            item.append(element('p', 'deps-advisory-summary', advisory.summary));
        if (advisory.fixed.length)
            item.append(element('p', 'fx-note deps-advisory-fixed', `Fixed in ${advisory.fixed.join(', ')}`));
        return item;
    }));
    return [asideSection('Advisories', list)];
}
function findingsSection(row, links) {
    if (!row.findings.length)
        return [];
    const list = element('ul', 'deps-findings');
    list.append(...row.findings.map(finding => {
        const item = element('li');
        item.append(levelState(finding), link(links({ page: 'issues', category: 'legal', query: row.item.name }), finding.message));
        return item;
    }));
    return [asideSection('Findings', list)];
}
/** A package's facts, each one its lockfile does not record reading so; then its advisories, chain, findings and line. */
export function packagePanel(row, links, close) {
    const { item, input } = row;
    const { aside, heading } = asidePanel('Package details', item.name, 'fx-aside fx-file');
    const closer = link(close, '', 'fx-close');
    closer.setAttribute('aria-label', 'Close package details');
    closer.title = 'Close package details';
    heading.append(closer, element('p', 'fx-aside-path', `${input.path}, line ${count(item.line)}`));
    const known = directness(row).kind;
    const flag = (name, value) => recordsFact(input, name) ? (value ? 'Yes' : 'No') : notRecorded();
    aside.append(facts(fact('Version', item.version ? element('span', 'deps-version', item.version) : notRecorded()), fact('Groups', item.groups.length ? groupsValue(item) : quiet('None')), fact('Direct', known === 'unrecorded' ? notRecorded() : known === 'direct' ? 'Yes' : 'No'), fact('License', licenseValue(item, input), kindNames[item.licenseKind], item.license === undefined || item.licenseSource === undefined ? undefined : licenseSourceLabels[item.licenseSource]), fact('Source', sourceValue(item)), fact('Checksum', checksumValue(item)), fact('Install scripts', flag('installScripts', item.installScripts)), ...item.deprecated === undefined ? [] : [fact('Deprecated', 'Yes', item.deprecated)]), ...advisoriesSection(row), ...chainSection(row), ...findingsSection(row, links));
    const source = element('p', 'fx-aside-links');
    source.append(link(links({ page: 'metrics', file: input.path, directory: parentPath(input.path), line: item.line }), `Open ${input.path} at line ${count(item.line)}`, 'fx-inline-link'));
    aside.append(source);
    return aside;
}
/**
 * The page at a commit without a package list: what is missing, and where the supported inputs are listed. Only the
 * summary's counts with no lockfile say the commit has none; without counts the inspection may predate the inventory.
 */
export function emptyDependencies(counts) {
    const empty = element('p', 'deps-empty', counts?.inputs === 0
        ? 'No dependency inventory for this commit: it has no lockfile and imports no SBOM. '
        : 'This inspection has no dependency data. Inspections made with an earlier Repometry version did not record it. ');
    empty.append(externalLink('https://github.com/idleware/repometry/blob/master/docs/cli.md#license-checks', 'Supported lockfiles'));
    return empty;
}
