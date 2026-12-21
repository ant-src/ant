import { dependencyCounts } from './viewer-dependency-data.js?v=479574fc48fa21e9e72dfd24c3cfee8539e69bf916efd9e5d4b2c8084fda5078';
import { count } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import * as metricFormat from './viewer-metric-format.js?v=dcbe32262f1433d733b28cc908ce6b99b5ec59a5cb7d6222108e793d9f8da35e';
import * as registry from './viewer-metric-registry.js?v=e5595675fa7e0ca1d94c6598fd1b8ade3d032a45591e4bcf676610b907a88faf';
/** One name per metric, for every page: Trends, the Overview figures, the Metrics and Issues summaries and columns. */
export const metricLabels = {
    coverage: 'Line coverage', lines: 'Physical lines', files: 'Analysed files', functions: 'Functions',
    complexity: 'Peak cyclomatic', cognitive: 'Cognitive complexity', duplication: 'Duplication',
    debt: 'Technical debt ratio', effort: 'Remediation time', smells: 'Code smells', 'code-lines': 'Code lines',
    classes: 'Classes', comments: 'Comment lines', security: 'Security findings', legal: 'Legal findings',
    'coverable-lines': 'Measured lines', 'covered-lines': 'Covered lines', 'uncovered-lines': 'Uncovered lines',
    'security-high': 'High severity', 'security-medium': 'Medium severity', 'security-low': 'Low severity',
    'osi-licenses': 'OSI-approved licenses', 'other-licenses': 'Other licenses', 'unknown-licenses': 'Unknown licenses',
    dependencies: 'Dependencies', 'direct-dependencies': 'Direct', lockfiles: 'Lockfiles', 'dependencies-with-findings': 'With findings',
    commits: 'Commits', contributors: 'Contributors',
};
/**
 * Security is graded like the other areas, by the worst finding's risk: none A, low or unclassified B, medium C,
 * high D, critical F. The letter grades the repository; the words name the risk the findings carry, never a level of
 * security ("high risk" is not "high security").
 */
export const securityGrades = ['A', 'B', 'C', 'D', 'F'];
export const securityRisks = ['No findings', 'Low risk', 'Medium risk', 'High risk', 'Critical risk'];
/** The lowest line coverage of each grade, in the steps of the coverage badge: A from 90%, F below 60%. */
const coverageSteps = [[.9, 'A'], [.8, 'B'], [.7, 'C'], [.6, 'D']];
/** Line coverage as a letter, coloured as the coverage badge colours it. */
export function coverageGrade(ratio) {
    return coverageSteps.find(([lowest]) => ratio >= lowest)?.[1] ?? 'F';
}
/** The grade by the worst finding, as the core grades security and legal: F critical, D high, C medium, B anything else, A none. */
export function findingGrade(counts) {
    return counts.critical ? 'F' : counts.high ? 'D' : counts.medium ? 'C' : counts.low || counts.unknown ? 'B' : 'A';
}
export const metricDefinitions = {
    coverage: 'Share of measured lines executed by tests, read from LCOV.',
    lines: 'All lines in inspected source files, including blanks and comments.',
    commits: 'Commits in the history up to the inspected commit.',
    contributors: 'Authors of those commits, by name and email after .mailmap.',
    files: 'Files in the inspection scope that a plugin analysed.',
    functions: 'Functions and methods found in inspected source files.',
    complexity: 'Highest cyclomatic complexity of any single function.',
    cognitive: 'Sum of cognitive complexity over all functions.',
    duplication: 'Share of code lines that belong to duplicated blocks.',
    debt: 'Estimated time to fix all code smells as a share of the estimated time to write the code (basic COCOMO).',
    effort: 'Estimated time to fix all code smells.',
    smells: 'Structural findings counted toward technical debt.',
    'code-lines': 'Lines of code, excluding blanks and comments.',
    classes: 'Classes found in inspected source files.',
    comments: 'Lines that contain only comments.',
    security: 'Findings from imported security scanners, all severities.',
    legal: 'Findings from the dependency license policy check.',
    'coverable-lines': 'Lines the coverage report measured.',
    'covered-lines': 'Measured lines executed by tests.',
    'uncovered-lines': 'Measured lines no test executed.',
    'security-high': 'High-severity findings from imported security scanners.',
    'security-medium': 'Medium-severity findings from imported security scanners.',
    'security-low': 'Low-severity findings from imported security scanners.',
    'osi-licenses': 'Checked dependencies under a license the Open Source Initiative approved.',
    'other-licenses': 'Checked dependencies under a known license the Open Source Initiative has not approved.',
    'unknown-licenses': 'Checked dependencies whose license is missing or could not be identified.',
    dependencies: 'Packages the lockfiles and imported SBOMs list.',
    'direct-dependencies': 'Packages the project requires itself, where the lockfile records it.',
    lockfiles: 'Lockfiles and imported SBOMs that list packages.',
    'dependencies-with-findings': 'Packages with a finding from the dependency license policy check.',
};
/** Metrics where a lower value is better. Coverage is better higher; the rest are neutral. */
const lowerIsBetter = new Set(['complexity', 'cognitive', 'duplication', 'debt', 'effort', 'smells', 'security', 'legal',
    'uncovered-lines', 'unknown-licenses', 'security-high', 'security-medium', 'security-low']);
/**
 * The metrics other plugins declare, from the summary's catalog. Repometry's own metrics keep their typed fields and
 * hand-made surfaces, so a catalog that lists them changes nothing on screen.
 */
let plugins = [];
let pluginKeys = new Map();
let historyIndex = new Map();
export function useCatalog(catalog) {
    historyIndex = registry.catalogIndex(catalog);
    plugins = registry.metricSpecs(catalog ?? []).filter(spec => !registry.isBuiltin(spec.descriptor));
    pluginKeys = registry.byKey(plugins);
}
/** A detail's own catalog may name metrics the history does not, as when its inspection is newer than the summary. */
export function extendCatalog(catalog) {
    const known = new Set(plugins.map(spec => spec.descriptor.id));
    const added = (catalog ?? []).filter(descriptor => !registry.isBuiltin(descriptor) && !known.has(descriptor.id));
    if (!added.length)
        return;
    plugins = registry.metricSpecs([...plugins.map(spec => spec.descriptor), ...added]);
    pluginKeys = registry.byKey(plugins);
}
export function pluginMetrics() {
    return plugins;
}
export function pluginSpec(metric) {
    return metric in metricLabels ? undefined : pluginKeys.get(metric);
}
export function isMetric(value) {
    return value != null && (value in metricLabels || pluginKeys.has(value));
}
export function labelOf(metric) {
    return pluginSpec(metric)?.label ?? metricLabels[metric];
}
export function definitionOf(metric) {
    const spec = pluginSpec(metric);
    return spec ? spec.descriptor.description ?? '' : metricDefinitions[metric];
}
/** Which way is better: the green and red of changes and the flags on a chart follow it. */
export function betterOf(metric) {
    const spec = pluginSpec(metric);
    if (spec)
        return spec.descriptor.better;
    return lowerIsBetter.has(metric) ? 'lower' : metric === 'coverage' ? 'higher' : 'none';
}
export function legalFindings({ high, medium, low, unknown }) {
    return high + medium + low + unknown;
}
function securityTotal(context) {
    return context?.security ? Object.values(context.security).reduce((total, value) => total + value, 0) : null;
}
/** Where each of Repometry's own metrics is read: the history entry, its quality summary, or its scanner context. */
const readers = {
    coverage: report => report.lineCoverage && report.lineCoverage.total > 0 ? report.lineCoverage.covered / report.lineCoverage.total : null,
    lines: report => report.lines,
    files: report => report.files,
    functions: report => report.functions,
    complexity: report => report.maxComplexity,
    cognitive: (_, quality) => quality?.cognitiveComplexity,
    duplication: (_, quality) => quality?.duplication?.ratio,
    debt: (_, quality) => quality?.maintainability?.debtRatio,
    effort: (_, quality) => quality?.maintainability?.effortMinutes,
    smells: (_, quality) => quality?.maintainability?.smells,
    'code-lines': (_, quality) => quality?.codeLines,
    // Recorded from this Repometry version on, and not in a shallow clone: older inspections read as unmeasured.
    commits: report => report.commitCount,
    contributors: report => report.contributorCount,
    classes: (_, quality) => quality?.classes,
    comments: (_, quality) => quality?.comments,
    security: (_, __, context) => securityTotal(context),
    legal: (_, quality) => quality?.legal === undefined ? null : legalFindings(quality.legal),
    'coverable-lines': report => report.lineCoverage?.total,
    'covered-lines': report => report.lineCoverage?.covered,
    'uncovered-lines': report => report.lineCoverage ? report.lineCoverage.total - report.lineCoverage.covered : null,
    'security-high': (_, __, context) => context?.security?.high,
    'security-medium': (_, __, context) => context?.security?.medium,
    'security-low': (_, __, context) => context?.security?.low,
    'osi-licenses': (_, quality) => quality?.legal?.licenseKinds?.osi,
    'other-licenses': (_, quality) => quality?.legal?.licenseKinds?.other,
    'unknown-licenses': (_, quality) => quality?.legal?.licenseKinds?.unknown,
    dependencies: report => dependencyCounts(report)?.total,
    'direct-dependencies': report => dependencyCounts(report)?.direct,
    lockfiles: report => dependencyCounts(report)?.inputs,
    'dependencies-with-findings': report => dependencyCounts(report)?.withFindings,
};
/** Where the maintainability grade covers only some files, as in a repository some plugins cannot measure, it says so. */
export function gradeScope(quality) {
    const scope = quality?.maintainability?.gradeCoverage;
    return scope && scope.measuredFiles < scope.totalFiles ? `Graded on ${count(scope.measuredFiles)} of ${count(scope.totalFiles)} files` : undefined;
}
/** A metric's value at a commit; null where the commit has no such measurement. */
export function metricValue(report, metric, quality, context) {
    const spec = pluginSpec(metric);
    if (spec)
        return registry.commitValue(historyIndex, report, spec);
    return readers[metric]?.(report, quality, context) ?? null;
}
export function isPercent(metric) {
    const spec = pluginSpec(metric);
    if (spec)
        return spec.descriptor.unit === 'ratio';
    return metric === 'coverage' || metric === 'duplication' || metric === 'debt';
}
/**
 * How a metric reads: another plugin's by its descriptor, Repometry's own as a descriptor would declare it, so both
 * format and compare alike.
 */
function reading(metric) {
    const spec = pluginSpec(metric);
    if (spec)
        return spec;
    return { descriptor: { unit: isPercent(metric) ? 'ratio' : metric === 'effort' ? 'minutes' : 'count', better: betterOf(metric) } };
}
export function formatMetric(value, metric) {
    return metricFormat.format(reading(metric), value);
}
export const size = metricFormat.size;
/** Remediation time in hours and minutes: 45 min, 2 h, 3 h 20 min. */
export const duration = metricFormat.duration;
/**
 * Signed change between two values of one metric, in percentage points for ratios. Whether it is good news follows
 * which way is better: down for what is better lower, up for coverage; other metrics are neutral.
 */
export function difference(value, before, metric) {
    return metricFormat.difference(reading(metric), value, before);
}
