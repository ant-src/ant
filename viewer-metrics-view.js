import { columnMenu, tableColumns } from './viewer-columns.js?v=91894755998e77d1974469e3607ea5681307da0b256bd9f34ba3f3069494bd4c';
import { pager, pressSegment, segmented } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { count, element, inside, scrollableTable } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { directorySummary, fileDetails } from './viewer-file-aside.js?v=54fdae1920a7c3dd9bf91d9d43c4331872b3c2353098a2a278b9d6290c9ac11a';
import { formatQuery, matches, parseQuery } from './viewer-filter.js?v=6c06968672be8ccb3c049a75b3314fc4c589aca5d64df98c8cadf8dd3af5e270';
import { pageSize } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
import { renderLanguages } from './viewer-language-bar.js?v=5630d42bd5ac47185cdcb8554d6daa9aa7fc7b0152957a47b721423d2bcc5328';
import { breadcrumbs, splitView } from './viewer-layout.js?v=a52ee0f5e96a8b61d0286adf5484fb11b782fba4a03136eec43d2f83b0f6948c';
import { findingIndex } from './viewer-locations.js?v=b93879c434896e8fb3b94038d4257898b76c56029d967bfc4eb9da6bf6b158b8';
import { labelOf } from './viewer-metrics.js?v=ca4297acac048174add2c1c460ef459c8c1fb38b593e8a9918d5254868fb959d';
import { queryField } from './viewer-query-field.js?v=702cd06a6970800e5d9eb30f19361b1724312a2d30f3f01bd133fd2f19cd5459';
import { suggest } from './viewer-suggest.js?v=39ddad6335c780143d589b4514e81f04315ff113b61025fda490a6d412db9a86';
import { markSort, metricsRow, sortableTable, unreadRow } from './viewer-table-cells.js?v=4a9458e7f4baadd8128ac6e66b7eee9d28a0561f4bbad2dd717428fc8731e631';
import { componentRows, entryRange, filteredFolderRows, folderRows, foldUnread, isGroup, listSummary, notInComponent, sortRows } from './viewer-table-rows.js?v=9aebab8bc79630f8c2405e6e0903d43e56a8183b672d3585519f5a209e95d27a';
import { aggregate, componentIndex, unreadFolders } from './viewer-totals.js?v=9a46df3bb5cff4fb635127827e118c3b737b9e9b1c38750548850f569d770047';
const groupChoices = [['folders', 'Folders'], ['files', 'Files'], ['components', 'Components']];
function tableNote(columns) {
    const effort = labelOf('effort');
    return 'A dash marks an unavailable measurement. Totals include measured files.'
        + (columns.some(column => column.label === effort) ? ` ${effort} is assigned to each finding’s primary file.` : '');
}
function componentHint(hint) {
    hint.hidden = false;
    hint.replaceChildren('No components are defined for this repository. Set the components key in ', element('code', '', 'repometry.config.json'), ' to compare groups of paths here.');
}
/** The Metrics page: a query, a grouping and columns over the folder's files, their languages, and the totals beside. */
export function metricsView(details, navigation, settings, directory, selectedFile) {
    const view = element('div', 'fx-view');
    const { metrics } = details;
    const columns = tableColumns();
    const scopeFiles = metrics.files.filter(entry => inside(entry.path, directory));
    const components = details.components ?? [];
    const facts = { components: componentIndex(components), findings: findingIndex(details.findings ?? []) };
    const state = {
        clauses: parseQuery(navigation.query ?? ''), text: '',
        group: isGroup(navigation.group) ? navigation.group : settings.mode === 'tree' ? 'folders' : 'files',
    };
    // Every link out of the view carries the query and the grouping, so a file opened from a selection keeps it.
    const linkTo = (options = {}) => navigation.href('metrics', { ...options, query: formatQuery(state.clauses), group: state.group });
    const trail = element('div');
    view.append(trail);
    const { split, main, showAside } = splitView();
    view.append(split);
    const pages = pager('File pages', refresh);
    const resort = () => {
        pages.page = 0;
        refresh();
    };
    const restart = () => {
        remember();
        resort();
    };
    const field = queryField(state.clauses, {
        suggestions: typed => suggest(typed, scopeFiles, facts, state.clauses),
        change: (next, typed) => {
            state.clauses = next;
            state.text = typed;
            restart();
        },
    });
    const grouping = segmented('Group by', groupChoices, state.group, value => {
        state.group = value;
        settings.mode = state.group === 'folders' ? 'tree' : 'list';
        restart();
    });
    const { menu, isVisible } = columnMenu(columns, settings, { totals: aggregate(directory, scopeFiles), files: scopeFiles }, resort);
    const tools = element('div', 'fx-tools fx-metrics-tools');
    tools.append(field.element, grouping, menu);
    const languages = element('div', 'fx-languages');
    const hint = element('p', 'fx-hint');
    hint.hidden = true;
    const table = sortableTable(columns, settings, resort);
    const footer = pages.footer();
    const tableWrap = scrollableTable(table.table, 'File and directory metrics');
    const note = element('p', 'fx-note');
    main.append(tools, languages, hint, tableWrap, footer, note);
    /** The URL follows the query, without a new history entry per keystroke. */
    function remember() {
        history.replaceState(history.state, '', navigation.href('metrics', {
            directory, ...(selectedFile ? { file: selectedFile.path } : {}), query: formatQuery(state.clauses), group: state.group
        }));
    }
    function selected(...except) {
        const kept = state.clauses.filter(clause => !except.includes(clause.kind));
        return scopeFiles.filter(entry => matches(entry, kept, facts, state.text));
    }
    function groupedRows(files, filtering) {
        hint.hidden = true;
        if (state.group === 'files')
            return files.map(entry => ({ entry, kind: 'file' }));
        if (state.group === 'folders')
            return filtering ? filteredFolderRows(files, directory) : folderRows(metrics.directories, files, directory);
        if (components.length)
            return componentRows(components, files, filtering);
        componentHint(hint);
        return [];
    }
    /** A component's name opens its files as a list, filtered by it. */
    function opener(row) {
        if (row.kind !== 'component' || row.entry.path === notInComponent)
            return undefined;
        return () => {
            state.group = 'files';
            settings.mode = 'list';
            pressSegment(grouping, 'Files');
            field.set([...state.clauses.filter(clause => clause.kind !== 'component'), { kind: 'component', value: row.entry.path }]);
        };
    }
    function toggleFold() {
        settings.unanalysed = !settings.unanalysed;
        refresh();
    }
    function sidePanel(files, filtering) {
        return selectedFile
            ? fileDetails(details, selectedFile, { ...navigation, href: (target, options) => target === 'metrics' ? linkTo(options) : navigation.href(target, options) })
            : directorySummary(aggregate(directory, files), files, filtering ? `${count(files.length)} of ${count(scopeFiles.length)} files selected` : undefined);
    }
    function refresh() {
        const files = selected();
        const filtering = state.clauses.length > 0 || state.text !== '';
        trail.replaceChildren(breadcrumbs('metrics', { href: (_, options) => linkTo(options) }, directory));
        // An empty trail would still take a gap of the view's layout.
        trail.hidden = directory === '';
        renderLanguages(languages, selected('lang', 'analysed'), state.clauses, next => field.set(next));
        const sort = columns[settings.sort] ?? columns[0];
        const rows = sortRows(groupedRows(files, filtering), settings.sort === 0, sort.value, settings.ascending);
        markSort(table.headers, isVisible, settings);
        table.headers[0].querySelector('button').textContent = state.group === 'components' ? 'Component' : 'Path';
        const keep = state.clauses.some(clause => clause.kind === 'analysed' || clause.kind === 'lockfile');
        const { display, folded } = foldUnread(rows, unreadFolders(scopeFiles), keep, settings.unanalysed);
        const visible = pages.slice(display, pageSize);
        const visibleColumns = columns.slice(1).filter((_, index) => isVisible(index + 1));
        const context = { group: state.group, columns: visibleColumns, linkTo, selected: selectedFile?.path };
        table.body.replaceChildren(...visible.map(row => row.kind === 'unread'
            ? unreadRow(folded, visibleColumns.length + 1, settings.unanalysed, toggleFold) : metricsRow(row, context, opener(row))));
        pages.result.textContent = listSummary(state.group, {
            rows: rows.length, display: display.length, files: files.length, scope: scopeFiles.length,
            range: entryRange(display, pages.page * pageSize, visible.length)
        }, filtering, !hint.hidden);
        tableWrap.hidden = rows.length === 0;
        footer.hidden = !pages.result.textContent;
        note.hidden = rows.length === 0;
        note.textContent = tableNote(visibleColumns);
        showAside(sidePanel(files, filtering));
    }
    refresh();
    return view;
}
