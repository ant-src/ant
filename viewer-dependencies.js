import { columnsDropdown, columnToggle } from './viewer-columns.js?v=91894755998e77d1974469e3607ea5681307da0b256bd9f34ba3f3069494bd4c';
import { multiChoice, pager, searchField, segmented } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { offersAdvisories } from './viewer-advisory-rows.js?v=8a2b9783f5e0ddb4bab61fea8cca90a71e2dc10e47246be59d8b0073a005abda';
import { advisoriesView, viewSwitch } from './viewer-dependency-advisories.js?v=7aaa8d63b35d889a0226f6284fb77385097e4c2603b97bd48a6412dabf723193';
import { emptyDependencies, packagePanel, totalsPanel } from './viewer-dependency-aside.js?v=64f688b6862620a0113b196ee82aa8f2a85f67ce90685fd7ae7ea888b45f3dfa';
import { dependencyColumns } from './viewer-dependency-cells.js?v=3352c4756750fda1ddc5f03a6807349b9015b3d1a47d8f8a1cd73b2abe9e3c2e';
import { dependencyRows, ecosystemOf, filterRows, findRow, groupOptions, groupsLabel, packageRoute, recordsDirect, showOptions, unlabelled } from './viewer-dependency-rows.js?v=085ae8f45037de7881ce8c4ddb16deeb637219272baf11d18c2cb77dd14ef22d';
import { collator, compareValues, count, element, link, quantity, scrollableTable } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { pageSize } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
import { splitView } from './viewer-layout.js?v=a52ee0f5e96a8b61d0286adf5484fb11b782fba4a03136eec43d2f83b0f6948c';
import { markSort, sortableTable, spokenList } from './viewer-table-cells.js?v=4a9458e7f4baadd8128ac6e66b7eee9d28a0561f4bbad2dd717428fc8731e631';
/**
 * The reader's choices while the viewer stays open, from commit to commit: the sort, the columns and the groups.
 * They stay out of the URL and out of storage, as the Metrics page's columns do.
 */
const settings = { sort: 0, ascending: true, columns: new Map(), groups: new Set() };
/** Each inspection's rows, made once: the inventory may be shared, the findings are the inspection's own. */
const rowCache = new WeakMap();
function rowsOf(details, inventory) {
    const known = rowCache.get(details);
    if (known?.inventory === inventory)
        return known.rows;
    const rows = dependencyRows(inventory, details.findings);
    rowCache.set(details, { inventory, rows });
    return rows;
}
/** A package's name as the Metrics list names a file: the scope as context, the name as the subject. */
function packageLabel(name) {
    const label = element('span', 'fx-entry-label');
    const slash = name.lastIndexOf('/');
    if (slash > 0)
        label.append(element('span', 'fx-entry-folder', name.slice(0, slash + 1)));
    label.append(element('span', 'fx-entry-name', name.slice(slash + 1)));
    return label;
}
function tableRow(row, columns, shown, target, selected, several) {
    const result = element('tr');
    const name = element('th', 'fx-path-column');
    name.scope = 'row';
    const anchor = link(target, '', 'fx-entry');
    anchor.append(packageLabel(row.item.name));
    if (selected) {
        anchor.setAttribute('aria-current', 'true');
        result.dataset.selected = '';
    }
    name.append(anchor);
    // A lockfile fact shows as a tag on the name only while its own column is off.
    for (const column of columns) {
        const tag = !shown.includes(column) && column.tag?.(row);
        if (tag)
            name.append(element('span', 'fx-entry-tag', tag));
    }
    // With several lockfiles, the package's own one sits under its name, as the Overview lists it, unless its column is on.
    if (several && !shown.some(column => column.id === 'lockfile'))
        name.append(element('span', 'deps-name-lockfile', row.input.path));
    result.append(name, ...shown.map(column => {
        const cell = element('td', column.numeric ? 'numeric' : '');
        cell.append(column.cell(row));
        return cell;
    }));
    return result;
}
/** The groups filter: the Issues page's dropdown, a section per lockfile, since each package manager has its own labels. */
function groupFilter(inventory, change) {
    const options = groupOptions(inventory.inputs);
    const several = inventory.inputs.length > 1;
    const byKey = new Map(options.map(option => [option.key, option]));
    const entries = inventory.inputs.flatMap(input => {
        const own = options.filter(option => option.input === input).map(option => [option.key, option.label || unlabelled, option.count]);
        if (!several || !own.length)
            return own;
        const head = element('div', 'deps-groups-head');
        const ecosystem = ecosystemOf(input);
        head.append(element('code', '', input.path), ...ecosystem ? [element('span', '', ecosystem)] : []);
        return [head, ...own];
    });
    const filter = multiChoice({ text: 'Groups', all: 'All groups', plural: 'groups',
        label: values => groupsLabel(values.map(key => byKey.get(key)), several) }, entries, () => {
        settings.groups = filter.values;
        change();
    }, settings.groups);
    filter.element.classList.add('deps-groups');
    return filter;
}
/**
 * The note under the table: the lockfiles this inspection has no dependency links for. It states the inspection, never
 * the format, since an inspection made before the links were read looks the same as a lockfile without them.
 */
function linksNote(inventory) {
    const unlinked = inventory.inputs.filter(input => !input.facts.includes('edges')).map(input => input.path);
    return unlinked.length ? `This inspection has no dependency links for ${spokenList(unlinked)}.` : '';
}
/**
 * The Dependencies page for an inspection's inventory; links keep the page's commit. The summary's counts at the commit
 * say whether its advisories were checked, which the totals' note reports and which offers the Advisories view.
 */
export function dependenciesView(details, inventory, route, links, counts) {
    const view = element('div', 'fx-view');
    if (!inventory.inputs.length) {
        view.append(emptyDependencies(counts));
        return view;
    }
    const rows = rowsOf(details, inventory);
    // The Advisories view exists only where the advisories were checked and some package has one.
    const advisories = offersAdvisories(counts, inventory);
    if (advisories && route.view === 'advisories') {
        view.append(advisoriesView(rows, inventory, route.query ?? '', links, counts));
        return view;
    }
    const directKnown = inventory.inputs.some(recordsDirect);
    const state = { query: route.query ?? '', show: route.show === 'direct' && !directKnown ? undefined : route.show };
    const selected = findRow(rows, route.package, route.lockfile, route.line);
    const pageLink = (options = {}) => links({ page: 'dependencies', query: state.query.trim(), show: state.show, ...options });
    const rowLink = (row) => pageLink(packageRoute(rows, row));
    const { split, main, showAside } = splitView();
    view.append(split);
    const search = searchField('Filter packages', 'Filter by package, version or license');
    search.label.classList.add('fx-field-bare');
    search.input.value = state.query;
    // Without a lockfile that records directness there is no Direct segment; the note under the table says why.
    const modes = segmented('Show', showOptions(inventory.inputs), state.show ?? '', value => {
        state.show = (value || undefined);
        restart();
    });
    const groups = groupFilter(inventory, () => restart());
    const columns = dependencyColumns(inventory.inputs, advisories ? row => links({ page: 'dependencies', view: 'advisories', query: row.item.name }) : undefined);
    const isShown = (column) => settings.columns.get(column.id) ?? column.on;
    const { menu, toggles } = columnsDropdown();
    for (const column of columns) {
        toggles.append(columnToggle(column.label, isShown(column), checked => {
            settings.columns.set(column.id, checked);
            if (!checked && settings.sort === columns.indexOf(column) + 1)
                settings.sort = 0;
            refresh();
        }).label);
    }
    const tools = element('div', 'fx-tools fx-metrics-tools');
    tools.append(...advisories ? [viewSwitch(false, links)] : [], search.label, modes, groups.element, menu);
    const table = sortableTable([{ label: 'Package' }, ...columns.map(column => ({ label: column.label, numeric: column.numeric ?? false, ascending: true }))], settings, () => {
        pages.page = 0;
        refresh();
    });
    const tableWrap = scrollableTable(table.table, 'Dependencies');
    const pages = pager('Package pages', refresh);
    const note = element('p', 'fx-note', linksNote(inventory));
    note.hidden = !note.textContent;
    main.append(tools, tableWrap, pages.footer(), note);
    function restart() {
        pages.page = 0;
        // The URL follows the search and the view, without a new history entry per keystroke.
        history.replaceState(history.state, '', pageLink(selected ? packageRoute(rows, selected) : {}));
        refresh();
    }
    function sorted(list) {
        const column = columns[settings.sort - 1];
        if (!column)
            return settings.ascending ? list : list.reverse();
        const direction = settings.ascending ? 1 : -1;
        return list.sort((a, b) => compareValues(column.sort(a), column.sort(b)) * direction || collator.compare(a.item.name, b.item.name));
    }
    function listed() {
        return sorted(filterRows(rows, { show: state.show, query: state.query, groups: settings.groups }));
    }
    function refresh() {
        const list = listed();
        const shown = columns.filter(isShown);
        markSort(table.headers, index => index === 0 || isShown(columns[index - 1]), settings);
        const visible = pages.slice(list, pageSize);
        const first = pages.page * pageSize;
        table.body.replaceChildren(...visible.map(row => tableRow(row, columns, shown, rowLink(row), row === selected, inventory.inputs.length > 1)));
        const filtering = list.length !== rows.length;
        pages.result.textContent = !list.length ? 'No packages match these filters.'
            : list.length > pageSize ? `${count(first + 1)}–${count(first + visible.length)} of ${quantity(list.length, 'package')}`
                : filtering ? `${quantity(list.length, 'package')} of ${count(rows.length)}` : quantity(list.length, 'package');
        tableWrap.hidden = list.length === 0;
        showAside(selected ? packagePanel(selected, links, pageLink()) : totalsPanel(list, inventory.inputs, links, counts));
    }
    search.input.addEventListener('input', () => {
        state.query = search.input.value;
        restart();
    });
    // A chosen package opens on the page of the list that holds it.
    if (selected) {
        const index = listed().indexOf(selected);
        if (index > 0)
            pages.page = Math.floor(index / pageSize);
    }
    refresh();
    return view;
}
