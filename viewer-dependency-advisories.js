// The Dependencies page's Advisories view: the known advisories as a table, each with the packages it affects, and their totals.
import { advisoryColumns, advisoryRows, chainText, filterAdvisories, packageVersion, sortAdvisories } from './viewer-advisory-rows.js?v=8a2b9783f5e0ddb4bab61fea8cca90a71e2dc10e47246be59d8b0073a005abda';
import { pager, searchField, segmented } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { advisoryTotalsPanel } from './viewer-dependency-aside.js?v=64f688b6862620a0113b196ee82aa8f2a85f67ce90685fd7ae7ea888b45f3dfa';
import { levelState } from './viewer-dependency-cells.js?v=3352c4756750fda1ddc5f03a6807349b9015b3d1a47d8f8a1cd73b2abe9e3c2e';
import { packageRoute } from './viewer-dependency-rows.js?v=085ae8f45037de7881ce8c4ddb16deeb637219272baf11d18c2cb77dd14ef22d';
import { element, externalLink, link, scrollableTable } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { pageSize } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
import { tableSummary } from './viewer-profile-table.js?v=d38bac7d5cc1a7835068b420acc0ff97fe17b77f6cde69ba4a9422b75a0c0a47';
import { splitView } from './viewer-layout.js?v=a52ee0f5e96a8b61d0286adf5484fb11b782fba4a03136eec43d2f83b0f6948c';
import { markSort, sortableTable } from './viewer-table-cells.js?v=4a9458e7f4baadd8128ac6e66b7eee9d28a0561f4bbad2dd717428fc8731e631';
/** The reader's sort while the viewer stays open, by column, so it survives a commit whose table lacks a column. */
const settings = { sort: 'level', ascending: true };
/** The page's two views; a switch leaves the other view's search behind, since a CVE matches no package. */
export function viewSwitch(advisories, links) {
    return segmented('View', [['', 'Packages'], ['advisories', 'Advisories']], advisories ? 'advisories' : '', value => {
        location.hash = links({ page: 'dependencies', ...value ? { view: 'advisories' } : {} });
    });
}
/** One line per affected package, so the package, its chain and nothing else line up across the row. */
function lines(row, line) {
    return row.packages.map(item => {
        const result = line(item);
        result.classList.add('deps-advisory-line');
        return result;
    });
}
function cell(column, row, packageLink) {
    const { advisory } = row;
    if (column.id === 'advisory') {
        const head = element('th', 'fx-path-column');
        head.scope = 'row';
        head.append(externalLink(advisory.url, row.label, 'deps-advisory-link'));
        return head;
    }
    const result = element('td', column.numeric ? 'numeric' : '');
    if (column.id === 'level')
        result.append(levelState(advisory));
    else if (column.id === 'cvss')
        result.textContent = advisory.cvss === undefined ? '' : advisory.cvss.toFixed(1);
    else if (column.id === 'package') {
        result.append(...lines(row, item => {
            const anchor = link(packageLink(item), item.item.name, 'deps-advisory-package');
            if (item.item.version)
                anchor.append(element('span', 'deps-version', `@${item.item.version}`));
            anchor.title = packageVersion(item);
            return anchor;
        }));
    }
    else if (column.id === 'fixed')
        result.append(element('span', 'deps-advisory-fixed-in', advisory.fixed.join(', ')));
    else if (column.id === 'chain') {
        result.append(...lines(row, item => {
            const text = chainText(item);
            const chain = element('span', 'deps-advisory-chain', text ?? ' ');
            if (text)
                chain.title = text;
            return chain;
        }));
    }
    else
        result.append(element('span', 'deps-advisory-text', advisory.summary));
    return result;
}
/**
 * The Advisories view: one row per advisory, the most severe first, each linked to its own page and to the packages it
 * affects on the Packages view. The search filters by advisory, package or summary; the totals follow the rows in view.
 */
export function advisoriesView(rows, inventory, query, links, counts) {
    const all = advisoryRows(inventory, rows);
    const columns = advisoryColumns(all);
    const state = { query };
    const packageLink = (item) => links({ page: 'dependencies', ...packageRoute(rows, item) });
    const { split, main, showAside } = splitView();
    const search = searchField('Filter advisories', 'Filter by advisory, package or summary');
    search.label.classList.add('fx-field-bare');
    search.input.value = state.query;
    const tools = element('div', 'fx-tools fx-metrics-tools');
    tools.append(viewSwitch(true, links), search.label);
    // The table sorts by index; the reader's choice is kept by column, and falls back to the level where that column is absent.
    const sorting = { sort: Math.max(0, columns.findIndex(column => column.id === settings.sort)), ascending: settings.ascending };
    if (columns[sorting.sort].id !== settings.sort)
        Object.assign(sorting, { sort: 1, ascending: true });
    const table = sortableTable(columns.map(column => ({ label: column.label, numeric: column.numeric ?? false, ascending: column.ascending })), sorting, () => {
        settings.sort = columns[sorting.sort].id;
        settings.ascending = sorting.ascending;
        pages.page = 0;
        refresh();
    });
    table.table.classList.add('deps-advisory-table');
    const tableWrap = scrollableTable(table.table, 'Advisories');
    const pages = pager('Advisory pages', refresh);
    main.append(tools, tableWrap, pages.footer());
    function refresh() {
        const list = sortAdvisories(filterAdvisories(all, state.query), columns[sorting.sort].id, sorting.ascending);
        markSort(table.headers, () => true, sorting);
        const visible = pages.slice(list, pageSize);
        const first = pages.page * pageSize;
        table.body.replaceChildren(...visible.map(row => {
            const line = element('tr');
            line.append(...columns.map(column => cell(column, row, packageLink)));
            return line;
        }));
        pages.result.textContent = list.length ? tableSummary(['advisory', 'advisories'], list.length, all.length, first, visible.length)
            : 'No advisories match this filter.';
        tableWrap.hidden = list.length === 0;
        showAside(advisoryTotalsPanel(list, inventory.inputs, counts));
    }
    search.input.addEventListener('input', () => {
        state.query = search.input.value;
        pages.page = 0;
        // The URL follows the search, without a new history entry per keystroke.
        history.replaceState(history.state, '', links({ page: 'dependencies', view: 'advisories', query: state.query.trim() }));
        refresh();
    });
    refresh();
    return split;
}
