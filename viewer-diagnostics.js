import { choice, choices, pager, searchField } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { contains, element, link, quantity } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { fileHref } from './viewer-file-figures.js?v=5422552e324ca9259c946f825ee109dcd7b8b3cad7327f7c0f8ec014069221eb';
import { pageSize } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
const diagnosticStates = { failed: 'Failed', blocked: 'Blocked', partial: 'Partial' };
function diagnosticItem(row, navigation, files) {
    const item = element('li');
    const heading = element('div', 'fx-event-heading');
    const state = element('span', 'fx-state', diagnosticStates[row.state]);
    state.dataset.state = row.state;
    heading.append(element('code', 'fx-path', row.operation), state);
    item.append(heading, element('p', '', row.message));
    if (row.path)
        item.append(files.has(row.path) ? link(fileHref(navigation, row.path), row.path, 'fx-inline-link') : element('code', 'fx-path', row.path));
    return item;
}
/** The Diagnostics page: what the analysis could not do, filtered by a search, an operation and a state. */
export function diagnosticsView(details, navigation) {
    const { diagnostics, metrics } = details;
    const view = element('section', 'fx-view panel fx-events');
    const path = navigation.file;
    const scoped = path ? diagnostics.filter(row => row.path === path) : diagnostics;
    if (path) {
        const scope = element('div', 'fx-file-heading');
        scope.append(element('code', 'fx-path', path), link(navigation.href('diagnostics'), 'All diagnostics', 'fx-inline-link'));
        view.append(scope);
    }
    if (!scoped.length) {
        view.append(element('p', 'fx-note', path ? 'No analysis diagnostics for this file.' : 'No analysis diagnostics for this commit.'));
        return view;
    }
    const search = searchField('Search diagnostics', 'Operation, path or message');
    const operation = choice('Operation', choices('All operations', scoped.map(row => row.operation)), '');
    const state = choice('State', choices('All states', scoped.map(row => row.state), diagnosticStates), '');
    const tools = element('div', 'fx-tools');
    tools.append(search.label, operation.label, state.label);
    const events = element('ul', 'fx-event-list');
    const nav = pager('Diagnostic pages', render);
    view.append(tools, nav.result, events, nav.section);
    const files = new Set(metrics.files.map(entry => entry.path));
    const picked = (select, value) => !select.value || select.value === value;
    function render() {
        const query = search.input.value.trim().toLowerCase();
        const matches = scoped.filter(row => picked(state.select, row.state) && picked(operation.select, row.operation)
            && contains(query, [row.operation, row.path, row.message]));
        nav.result.textContent = matches.length ? quantity(matches.length, 'diagnostic') : 'No diagnostics match these filters.';
        events.replaceChildren(...nav.slice(matches, pageSize).map(row => diagnosticItem(row, navigation, files)));
    }
    const reset = () => { nav.page = 0; render(); };
    search.input.addEventListener('input', reset);
    operation.select.addEventListener('change', reset);
    state.select.addEventListener('change', reset);
    render();
    return view;
}
