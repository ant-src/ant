import { element } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { lineCount } from './viewer-pull-trend.js?v=65b4a0acd601814d83dd31c29fe704e0a1d7a5b975acc4e6f1da0990e4cfeeec';
const findingReasons = {
    'reports-unavailable': 'Save inspections for the base and head commits to compare findings.',
    'findings-unavailable': 'One or both revisions lack findings data.',
    'partial-inspection': 'One or both revisions have incomplete analysis.',
    'analysis-changed': 'The base and head used different analysis settings.',
};
export function reviewFiles(review) {
    const section = element('section', 'pull-section');
    section.append(element('h3', '', 'Changed files'));
    const { diff } = review;
    if (diff.excludedPaths?.length) {
        section.append(element('p', 'detail pull-exclusions', `Path exclusions · ${diff.excludedPaths.join(', ')}`));
    }
    if (diff.files.length === 0 && diff.gaps.length === 0) {
        section.append(element('p', 'detail', diff.status === 'unavailable' ? 'Provide LCOV for this head revision to inspect its changed lines.'
            : 'No added or modified source lines in the inspected scope.'));
        return section;
    }
    const files = new Map(diff.uncovered.map(file => [file.path, file.lines]));
    const gaps = new Map(diff.gaps.map(gap => [gap.path, gap.reason]));
    const rows = [...diff.files].sort((left, right) => missedCount(right) - missedCount(left) || right.addedLines - left.addedLines)
        .map(record => {
        const { path, addedLines, covered, total } = record;
        const label = element('th');
        const parts = path.split('/');
        for (const [index, part] of parts.entries()) {
            label.append(part);
            if (index < parts.length - 1)
                label.append('/', element('wbr'));
        }
        label.scope = 'row';
        const missing = files.get(path);
        const gap = gaps.get(path);
        gaps.delete(path);
        if (missing) {
            const details = element('details', 'pull-missed-lines');
            details.append(element('summary', '', `${lineCount(missing.length)} missed ${missing.length === 1 ? 'line' : 'lines'}`), element('span', '', lineRanges(missing).join(', ')));
            label.append(details);
        }
        if (gap)
            label.append(element('p', 'detail', gap));
        const row = element('tr');
        row.append(label, cell(lineCount(addedLines), true), cell(covered === null || total === null ? '—' : `${lineCount(covered)} / ${lineCount(total)}`, true));
        return row;
    });
    if (rows.length > 0)
        section.append(table('Changed file coverage', ['File', 'Added lines', 'Covered / measured'], rows, 'pull-coverage-table'));
    if (gaps.size > 0) {
        const notes = element('ul', 'pull-gaps');
        for (const [path, reason] of gaps)
            notes.append(element('li', '', `${path} · ${reason}`));
        section.append(element('h4', '', 'Coverage gaps'), notes);
    }
    return section;
}
export function reviewIssues({ findings }) {
    const section = element('section', 'pull-section');
    section.append(element('h3', '', 'New issues'));
    if (findings.added === null || findings.added.length === 0) {
        section.append(element('p', 'detail', findings.reason ? findingReasons[findings.reason] : 'No new issues in the inspected scope.'));
        return section;
    }
    const rows = findings.added.map(finding => {
        const row = element('tr');
        const message = element('th', '', finding.message);
        message.scope = 'row';
        message.append(element('p', 'detail', [finding.tool, finding.rule].join(' · ')));
        const location = finding.path ? `${finding.path}${finding.line ? `:${finding.line}` : ''}` : '—';
        row.append(message, cell(location), cell(finding.level));
        return row;
    });
    section.append(table('Newly introduced findings', ['Finding', 'Source', 'Severity'], rows));
    return section;
}
function lineRanges(lines) {
    const ranges = [];
    for (let start = 0; start < lines.length;) {
        let end = start;
        while (lines[end + 1] === lines[end] + 1)
            end++;
        ranges.push(start === end ? String(lines[start]) : `${lines[start]}–${lines[end]}`);
        start = end + 1;
    }
    return ranges;
}
function missedCount({ covered, total }) {
    return covered === null || total === null ? -1 : total - covered;
}
function table(label, headers, rows, className = '') {
    const table = element('table', `pull-table ${className}`.trim());
    const thead = element('thead');
    const headings = element('tr');
    for (const text of headers) {
        const th = element('th', '', text);
        th.scope = 'col';
        headings.append(th);
    }
    thead.append(headings);
    const body = element('tbody');
    body.append(...rows);
    table.append(thead, body);
    table.setAttribute('aria-label', label);
    return table;
}
function cell(text, numeric = false) {
    return element('td', numeric ? 'numeric' : '', text);
}
