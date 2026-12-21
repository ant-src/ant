import { element } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { reviewFiles, reviewIssues } from './viewer-pull-sections.js?v=392baeabb9d8172767a05b604f0802fe62fe8a3aeb0cbd5728e6d1387d3ced88';
import { formatPercent, lineCount } from './viewer-pull-trend.js?v=65b4a0acd601814d83dd31c29fe704e0a1d7a5b975acc4e6f1da0990e4cfeeec';
const points = new Intl.NumberFormat(undefined, { signDisplay: 'exceptZero', maximumFractionDigits: 1 });
const gateWords = {
    passed: 'Gate passed', failed: 'Gate failed', 'not-applicable': 'Gate skipped', indeterminate: 'Gate pending data',
};
const gateStates = { passed: 'complete', indeterminate: 'partial' };
const coverageReasons = {
    'reports-unavailable': 'Save inspections for the base and head commits to compare total coverage.',
    'observations-unavailable': 'The saved inspections lack complete line coverage data.',
    'source-scope-unknown': 'The inspected source scope is unavailable for one of the revisions.',
    'source-scope-changed': 'The base and head used different source scopes.',
    'method-unknown': 'The coverage method is unavailable for one of the revisions.',
    'method-changed': 'The base and head used different coverage methods.',
    'head-coverage-changed': 'The review used a different LCOV input than the saved head inspection.',
};
export function renderPulls(container, records) {
    const heading = element('h2', '', 'Pull requests');
    // The page title stands outside the card, as on every other page; the review picker shares its row.
    const toolbar = element('div', 'section-heading pull-heading');
    toolbar.append(heading);
    const selection = element('section', 'panel');
    container.replaceChildren(toolbar, selection);
    if (records.length === 0) {
        selection.append(element('p', 'detail empty', 'No saved PR reviews. Run Repometry on a pull request with its base revision and PR number.'));
        return;
    }
    const view = element('div');
    selection.append(view);
    const display = (review) => view.replaceChildren(reviewSummary(review), reviewFiles(review), reviewIssues(review));
    display(records[0]);
    if (records.length === 1) {
        const number = records[0].number;
        if (number !== null)
            heading.append(element('span', 'pull-number', ` #${number}`));
        return;
    }
    const label = element('label', 'pull-picker', 'Saved review');
    const select = element('select');
    for (const [index, review] of records.entries()) {
        select.append(new Option(`#${review.number} · ${review.head.slice(0, 7)}`, String(index)));
    }
    label.append(select);
    toolbar.append(label);
    select.addEventListener('change', () => {
        const review = records[select.selectedIndex];
        if (review)
            display(review);
    });
}
/** Total coverage and how it moved from the base. */
function totalCoverage(coverage) {
    const total = coverage.head?.value == null ? 'Unavailable' : formatPercent(coverage.head.value);
    return [total, coverage.delta === null ? 'No comparable base coverage' : `${points.format(coverage.delta)} pp from base`];
}
/** Changed-line coverage, with the measured lines behind it or why there are none. */
function changedCoverage(diff) {
    if (diff.percent === null)
        return diff.status === 'not-applicable' ? 'No measured changed lines' : 'Coverage unavailable';
    return `${lineCount(diff.covered)} of ${lineCount(diff.total)} measured lines${diff.status === 'partial' ? ' · Partial' : ''}`;
}
/** New issues; where the gate counted a different number of quality issues, the line under the figure says so. */
function newIssues({ added, gate, qualityCount }) {
    const value = added === null ? 'Unavailable' : lineCount(added.length);
    if (gate && qualityCount !== null && qualityCount !== added?.length)
        return [value, `Gate counted ${lineCount(qualityCount)} quality issues`];
    return [value, added === null ? '' : 'Compared with base'];
}
function reviewSummary({ base, head, coverage, diff, findings }) {
    const header = element('div', 'pull-revisions');
    header.append(element('p', 'detail', 'Base '), element('code', '', base.slice(0, 7)), element('span', 'detail', '→'), element('p', 'detail', 'Head '), element('code', '', head.slice(0, 7)));
    const summary = element('div', 'pull-summary');
    summary.append(summaryMetric('Total coverage', ...totalCoverage(coverage), coverage.gate?.status), summaryMetric('Changed-line coverage', formatPercent(diff.percent), changedCoverage(diff), diff.gate?.status), summaryMetric('New issues', ...newIssues(findings), findings.gate?.status));
    const result = element('div', 'pull-summary-block');
    result.append(header, summary);
    const measured = coverage.base || coverage.head || coverage.gate;
    if (coverage.reason && measured)
        result.append(element('p', 'detail', coverageReasons[coverage.reason]));
    return result;
}
function summaryMetric(label, value, detail, gate) {
    const figure = element('div', 'pull-fact');
    figure.append(element('span', 'detail', label), element('strong', 'pull-value', value));
    if (detail)
        figure.append(element('p', 'detail', detail));
    if (gate) {
        const badge = element('span', 'status pull-gate', gateWords[gate] ?? gate);
        badge.dataset.status = gateStates[gate] ?? gate;
        figure.append(badge);
    }
    return figure;
}
