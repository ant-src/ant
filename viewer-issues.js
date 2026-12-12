import { choices, multiChoice, pager, searchField, segmented } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { basename, collator, contains, count, element, fact, facts, link, quantity, tallied } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { asidePanel, asideSection } from './viewer-file-aside.js?v=54fdae1920a7c3dd9bf91d9d43c4331872b3c2353098a2a278b9d6290c9ac11a';
import { pageSize } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
import { effortOf, issueCategories, issueGroup, issueLevels, levelOrder } from './viewer-issue-group.js?v=22a654a27664c17ec660bc181f168308b61aa1b97065b9652e9a16f78fc82f9a';
import { splitView } from './viewer-layout.js?v=a52ee0f5e96a8b61d0286adf5484fb11b782fba4a03136eec43d2f83b0f6948c';
import { atPath, findingIndex } from './viewer-locations.js?v=b93879c434896e8fb3b94038d4257898b76c56029d967bfc4eb9da6bf6b158b8';
import { duration, labelOf } from './viewer-metrics.js?v=ca4297acac048174add2c1c460ef459c8c1fb38b593e8a9918d5254868fb959d';
const severities = ['critical', 'high', 'medium', 'low', 'unknown'];
/** How often each value occurs: the tally a multiple choice offers. */
function tally(values, labels) {
    return choices('', values, labels).slice(1).map(([value, name]) => [value, name, values.filter(item => item === value).length]);
}
/** Whether a multiple choice lets the value through: none ticked means all. */
function allowed(values, value) {
    return values.size === 0 || values.has(value);
}
function searchable(item) {
    return [item.rule, item.message, item.path, ...(item.related?.map(location => location.path) ?? [])];
}
/** The findings grouped by rule: the most severe first, then the most frequent, then by name. */
function byRule(findings) {
    const groups = new Map();
    for (const item of findings) {
        const key = JSON.stringify([item.tool, item.rule, item.category, item.level]);
        const group = groups.get(key);
        if (group)
            group.push(item);
        else
            groups.set(key, [item]);
    }
    return [...groups.values()].sort((a, b) => levelOrder[a[0].level] - levelOrder[b[0].level]
        || b.length - a.length || collator.compare(a[0].rule, b[0].rule));
}
function summaryFacts(findings, rules) {
    const effort = effortOf(findings);
    // One severity would only repeat the total.
    const levels = severities.map(value => [value, findings.filter(item => item.level === value).length]).filter(([, total]) => total > 0);
    return facts(fact('Findings', count(findings.length)), fact('Rules', count(rules)), ...effort === undefined ? [] : [fact(labelOf('effort'), duration(effort))], ...levels.length > 1 ? levels.map(([value, total]) => fact(issueLevels[value], count(total))) : []);
}
function categorySection(findings) {
    const categories = tallied(findings.map(item => item.category));
    if (categories.size < 2)
        return [];
    return [asideSection('By category', facts(...[...categories].sort((a, b) => b[1] - a[1])
            .map(([name, total]) => fact(issueCategories[name] ?? name, count(total)))))];
}
function placesSection(findings, navigation, files) {
    const places = findingIndex(findings);
    if (!places.size)
        return [];
    const top = element('ol', 'fx-function-list fx-top-files');
    for (const [file, total] of [...places].sort((a, b) => b[1] - a[1] || collator.compare(a[0], b[0])).slice(0, 5)) {
        const row = element('li');
        const name = files.has(file) ? link(navigation.href('issues', { file }), basename(file), 'fx-top-file') : element('span', 'fx-top-file', basename(file));
        name.title = file;
        row.append(name, element('strong', 'fx-function-score', count(total)));
        top.append(row);
    }
    return [asideSection('Most affected files', top)];
}
/** Totals for the findings the filters select: how many, how much work, of what kind, and where they gather. */
function issueSummary(findings, rules, navigation, files) {
    const { aside } = asidePanel('Findings summary', 'Findings');
    aside.append(summaryFacts(findings, rules), ...categorySection(findings), ...placesSection(findings, navigation, files));
    return aside;
}
/** A file's findings name the file, with the way back to all of them. */
function fileScope(path, navigation) {
    const scope = element('div', 'fx-file-heading');
    scope.append(element('code', 'fx-path', path), link(navigation.href('issues'), 'All findings', 'fx-inline-link'));
    return scope;
}
/** The Findings page: the inspection's findings grouped by rule, filtered by a search, a severity, tools and categories. */
export function issuesView(details, navigation) {
    const { findings, metrics } = details;
    const view = element('div', 'fx-view fx-events');
    if (findings === undefined) {
        view.append(element('p', 'fx-note', 'Findings are unavailable for this inspection. Reinspect this commit to collect them.'));
        return view;
    }
    const path = navigation.file;
    const scoped = path ? findings.filter(item => atPath(item, path)) : findings;
    if (path)
        view.append(fileScope(path, navigation));
    if (!scoped.length) {
        view.append(element('p', 'fx-note', path ? 'No findings recorded for this file.' : 'No findings recorded for this commit.'));
        return view;
    }
    // One line of controls, as on Metrics: a search, the severities as a switch, and selects that appear only where they
    // can narrow something. The counts live in the sidebar, which follows the filters.
    const search = searchField('Search findings', 'Search rules, messages and paths');
    search.label.classList.add('fx-field-bare');
    // A link may arrive with a search, as the Profile's rules do: the list opens narrowed to it.
    search.input.value = navigation.query ?? '';
    const present = severities.filter(value => scoped.some(item => item.level === value));
    // A link may name a severity and categories, as the Overview's figures do: the list opens filtered, the controls show it.
    let level = present.find(value => value === navigation.level) ?? '';
    const severity = segmented('Severity', [['', 'All'], ...present.map(value => [value, issueLevels[value]])], level, value => {
        level = value;
        reset();
    });
    const tools = multiChoice({ text: 'Tool', all: 'All tools', plural: 'tools' }, tally(scoped.map(item => item.tool)), reset);
    const category = multiChoice({ text: 'Category', all: 'All categories', plural: 'categories' }, tally(scoped.map(item => item.category), issueCategories), reset, navigation.category?.split(','));
    const toolbar = element('div', 'fx-tools fx-metrics-tools');
    toolbar.append(search.label);
    if (present.length > 1)
        toolbar.append(severity);
    toolbar.append(category.element, tools.element);
    const list = element('div', 'fx-issue-list');
    const nav = pager('Finding pages', render);
    const { split, main, showAside } = splitView();
    main.append(toolbar, nav.result, list, nav.section);
    view.append(split);
    const files = new Set(metrics.files.map(entry => entry.path));
    const passes = (item, query) => allowed(tools.values, item.tool) && allowed(category.values, item.category)
        && (!level || item.level === level) && contains(query, searchable(item));
    function render() {
        const query = search.input.value.trim().toLowerCase();
        const chosen = scoped.filter(item => passes(item, query));
        const sorted = byRule(chosen);
        list.replaceChildren(...nav.slice(sorted, pageSize).map(group => issueGroup(group, navigation, files)));
        // The sidebar carries the counts; on screen this line speaks only when nothing matches, and it tells a screen
        // reader what the filters left.
        nav.result.textContent = chosen.length === 0 ? 'No findings match these filters.'
            : `${quantity(chosen.length, 'finding')} in ${quantity(sorted.length, 'rule')}`;
        nav.result.classList.toggle('visually-hidden', chosen.length > 0);
        showAside(issueSummary(chosen, sorted.length, navigation, files));
    }
    function reset() {
        nav.page = 0;
        remember();
        render();
    }
    /** The URL follows the filters, without a new history entry per change, so the view can be shared and reloaded. */
    function remember() {
        history.replaceState(history.state, '', navigation.href('issues', {
            ...(path ? { file: path } : {}), query: search.input.value.trim(), level,
            category: [...category.values].join(','),
        }));
    }
    search.input.addEventListener('input', reset);
    render();
    return view;
}
