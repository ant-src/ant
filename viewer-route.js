import { isPeriod, isTrendView } from './viewer-trend-data.js?v=1f10bd29d4a66762119237ac4dda0d80e386773b4fdb313f8100c9ae4230ea65';
export const pages = ['overview', 'metrics', 'dependencies', 'hotspots', 'trends', 'issues', 'diagnostics', 'settings', 'pulls'];
/** The Overview's quality areas by their names in the URL, as the badges link to them. */
export const areas = ['digest', 'maintainability', 'coverage', 'security', 'legal', 'dependencies'];
/** The route's parts by their names in the URL, in the order the URL lists them. */
const parameters = [['directory', 'dir'], ['file', 'file'], ['view', 'view'], ['period', 'period'], ['query', 'q'], ['group', 'group'],
    ['line', 'line'], ['category', 'category'], ['level', 'level'], ['rank', 'rank'], ['layer', 'layer'], ['area', 'area'],
    ['package', 'package'], ['lockfile', 'lockfile'], ['show', 'show']];
export function href(route) {
    const params = new URLSearchParams({ sha: route.sha });
    for (const [key, name] of parameters) {
        const value = route[key];
        if (value)
            params.set(name, String(value));
    }
    // Category lists read as written, category=structure,duplication, and so does a package, package=glob@10.4.5.
    return `#${route.page}?${params.toString().replaceAll('%2C', ',').replaceAll('%40', '@')}`;
}
/** The Overview at the same commit with another quality area, for the address bar: a bare commit becomes its sha. */
export function areaHash(hash, area) {
    const [rawPage = '', query = ''] = hash.slice(1).split('?', 2);
    const params = new URLSearchParams(query);
    if (rawPage && rawPage !== 'overview' && !params.has('sha'))
        params.set('sha', rawPage);
    params.set('area', area);
    return `#overview?${params.toString().replaceAll('%2C', ',')}`;
}
export function isFilePage(page) {
    return page === 'metrics' || page === 'hotspots' || page === 'issues' || page === 'diagnostics';
}
/** The pages that read the inspection's details; the summary's counts serve the rest. */
export function needsDetails(page) {
    return isFilePage(page) || page === 'overview' || page === 'settings' || page === 'dependencies';
}
/**
 * Reads the route from a location hash. A bare commit opens its Overview; an unknown commit reads as the newest one.
 * Components became a grouping of Metrics, so old links land there.
 */
export function readRoute(hash, commits, newest) {
    const [rawPage = '', query = ''] = hash.slice(1).split('?', 2);
    if (commits.has(rawPage))
        return { page: 'overview', sha: rawPage };
    const params = new URLSearchParams(query);
    const named = params.get('sha') ?? '';
    const sha = commits.has(named) ? named : newest;
    if (rawPage === 'components')
        return { page: 'metrics', sha, group: 'components' };
    const optional = (name) => params.get(name) ?? undefined;
    const view = optional('view');
    const period = optional('period');
    const area = optional('area');
    const show = optional('show');
    const line = Number(params.get('line'));
    return {
        page: pages.find(candidate => candidate === rawPage) ?? 'overview',
        sha,
        directory: optional('dir'),
        file: optional('file'),
        view: rawPage === 'dependencies' ? view === 'advisories' ? view : undefined : isTrendView(view) ? view : undefined,
        period: isPeriod(period) ? period : undefined,
        query: optional('q'),
        group: optional('group'),
        line: line > 0 ? line : undefined,
        category: optional('category'),
        level: optional('level'),
        rank: optional('rank'),
        area: areas.find(candidate => candidate === area),
        layer: optional('layer'),
        package: optional('package'),
        lockfile: optional('lockfile'),
        show: show === 'direct' || show === 'findings' ? show : undefined,
    };
}
