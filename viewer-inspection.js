import { usePluginMeasures } from './viewer-filter.js?v=6c06968672be8ccb3c049a75b3314fc4c589aca5d64df98c8cadf8dd3af5e270';
import { useLanguages } from './viewer-languages.js?v=8dda1cfa0ff464e93be30ce8df8dcaeb8db1bce0c7f96d4eab499290a7bc112c';
import { catalogIndex, entryValue } from './viewer-metric-registry.js?v=e5595675fa7e0ca1d94c6598fd1b8ade3d032a45591e4bcf676610b907a88faf';
import { extendCatalog, pluginMetrics } from './viewer-metrics.js?v=ca4297acac048174add2c1c460ef459c8c1fb38b593e8a9918d5254868fb959d';
/** How many rows a page of any list holds. */
export const pageSize = 50;
/** The inspection's own catalog: its file and folder values are indexed by it, not by the history's. */
let local = { catalog: undefined, index: new Map() };
export function useDetails(details) {
    const catalog = details.metrics.catalog;
    extendCatalog(catalog);
    useLanguages(details.metrics);
    local = { catalog, index: catalogIndex(catalog) };
    usePluginMeasures(measuredFileMetrics().map(spec => [spec.key, {
            label: spec.label, percent: spec.descriptor.unit === 'ratio', minutes: spec.descriptor.unit === 'minutes',
            read: (entry) => localValue(entry, spec),
        }]));
}
export function localCatalog() {
    return local.catalog;
}
/** A file's or a folder's value of a registry metric, read through this inspection's catalog. */
export function localValue(entry, spec) {
    return entryValue(local.index, entry, spec);
}
/** Whether this inspection ran the metric: a ratio ran where its denominator did. */
export function measured(descriptor) {
    return local.index.has(descriptor.ratio?.over ?? descriptor.id);
}
/** Registry metrics of files that this inspection ran. */
export function measuredFileMetrics() {
    return pluginMetrics().filter(spec => spec.descriptor.scope === 'file' && measured(spec.descriptor));
}
/** Coverage kinds beside line coverage (branches, functions), where the coverage report has them. */
export function coverageKinds() {
    return pluginMetrics().filter(spec => spec.plugin === 'repometry' && spec.group === 'Coverage' && spec.descriptor.unit === 'ratio'
        && spec.descriptor.scope === 'file');
}
