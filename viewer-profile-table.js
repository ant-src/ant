// A list that may run to tens of thousands of rows, as a profile's rules and patterns do in a monorepo.
import { multiChoice, pager, searchField } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { compareValues, count, element, tallied } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { pageSize } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
import { markSort, sortableTable } from './viewer-table-cells.js?v=4a9458e7f4baadd8128ac6e66b7eee9d28a0561f4bbad2dd717428fc8731e631';
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
/** Orders by a column: numbers by value, anything else as people read it. */
function byColumn(sort, ascending) {
    const direction = ascending ? 1 : -1;
    return (a, b) => direction * compareValues(sort(a), sort(b), collator);
}
/** The count beside the page buttons, as in Metrics: the page's range, how many the search kept, or how many there are. */
export function tableSummary(noun, shown, total, first, visible) {
    const [one, many] = noun;
    if (shown === 0)
        return `No ${many} match.`;
    if (shown > pageSize)
        return `${count(first + 1)}–${count(first + visible)} of ${count(shown)} ${many}`;
    if (shown !== total)
        return `${count(shown)} of ${count(total)} ${many}`;
    return `${count(shown)} ${shown === 1 ? one : many}`;
}
/** The facet's values with how many rows each has, by name. */
function facetOptions(rows, key) {
    return [...tallied(rows.map(key))].sort((a, b) => collator.compare(a[0], b[0])).map(([value, total]) => [value, value, total]);
}
function tableRow(row, columns) {
    const line = element('tr');
    for (const column of columns) {
        const cell = element('td', column.numeric ? 'numeric' : '');
        cell.append(column.cell(row));
        line.append(cell);
    }
    return line;
}
/**
 * A list searched, narrowed by one facet, sorted by any column, and paged, with the count beside the page buttons as
 * in Metrics. Only the page in view is built.
 */
export function pagedTable(spec) {
    const box = element('div', 'profile-table');
    if (!spec.rows.length) {
        box.append(element('p', 'detail', spec.empty));
        return box;
    }
    const haystacks = spec.rows.map(row => spec.search(row).toLowerCase());
    const state = { sort: -1, ascending: true };
    const pages = pager(`${spec.label} pages`, render);
    const reset = () => { pages.page = 0; render(); };
    const tools = element('div', 'fx-tools profile-table-tools');
    const search = searchField(`Search ${spec.noun[1]}`, `Search ${spec.noun[1]}`);
    search.label.classList.add('fx-field-bare');
    search.input.addEventListener('input', reset);
    const facet = spec.facet && multiChoice(spec.facet, facetOptions(spec.rows, spec.facet.key), reset);
    // A short list needs no controls: it is read at a glance.
    if (spec.controls || spec.rows.length > 10)
        tools.append(search.label);
    if (facet && !facet.element.hidden)
        tools.append(facet.element);
    // A first click sorts names from A and figures from the largest.
    const columns = spec.columns.map(column => ({ label: column.label, numeric: column.numeric ?? false, ascending: !column.numeric }));
    const { table, headers, body } = sortableTable(columns, state, reset);
    table.classList.add('profile-list');
    table.setAttribute('aria-label', spec.label);
    const frame = element('div', 'table-scroll fx-table-scroll');
    frame.append(table);
    if (tools.childElementCount)
        box.append(tools);
    box.append(frame, pages.footer());
    function selected() {
        const words = search.input.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
        const chosen = facet ? facet.values : new Set();
        const inFacet = (row) => chosen.size === 0 || chosen.has(spec.facet.key(row));
        return spec.rows.filter((row, index) => inFacet(row) && words.every(word => haystacks[index].includes(word)));
    }
    function render() {
        const shown = selected();
        if (state.sort >= 0)
            shown.sort(byColumn(spec.columns[state.sort].sort, state.ascending));
        markSort(headers, () => true, state);
        const visible = pages.slice(shown, pageSize);
        body.replaceChildren(...visible.map(row => tableRow(row, spec.columns)));
        frame.hidden = shown.length === 0;
        pages.result.textContent = tableSummary(spec.noun, shown.length, spec.rows.length, pages.page * pageSize, visible.length);
    }
    render();
    return box;
}
