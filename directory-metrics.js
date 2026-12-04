const qualityCounts = ['codeLines', 'commentLines', 'classes', 'cognitiveComplexity', 'churn'];
export function emptyMetrics(path) {
    return { path, lines: null, functions: null, complexity: null, lineCoverage: null, diagnosticCount: 0 };
}
function emptyDirectory(path) {
    return { ...emptyMetrics(path), files: 0, sizeMeasuredFiles: 0, coverageMeasuredFiles: 0 };
}
export function entry(entries, path, create) {
    const existing = entries.get(path);
    if (existing)
        return existing;
    const created = create(path);
    entries.set(path, created);
    return created;
}
export function rollUpFile(directories, file) {
    for (const path of parentDirectories(file.path))
        addToDirectory(entry(directories, path, emptyDirectory), file);
}
function addToDirectory(directory, file) {
    directory.files++;
    if (file.lines !== null)
        directory.sizeMeasuredFiles++;
    directory.lines = sumKnown(directory.lines, file.lines);
    if (file.bytes !== undefined)
        directory.bytes = plus(directory.bytes, file.bytes);
    directory.functions = sumKnown(directory.functions, file.functions);
    directory.complexity = addComplexity(directory.complexity, file.complexity);
    if (file.lineCoverage) {
        directory.coverageMeasuredFiles++;
        directory.lineCoverage = {
            covered: plus(directory.lineCoverage?.covered, file.lineCoverage.covered),
            total: plus(directory.lineCoverage?.total, file.lineCoverage.total),
        };
    }
    directory.diagnosticCount += file.diagnosticCount;
    if (file.quality)
        addQuality(quality(directory), file.quality);
}
export function quality(metrics) {
    return metrics.quality ??= {};
}
function addQuality(target, source) {
    for (const key of qualityCounts.filter(key => source[key] !== undefined))
        target[key] = plus(target[key], source[key]);
    if (source.duplication) {
        target.duplication = {
            duplicatedLines: plus(target.duplication?.duplicatedLines, source.duplication.duplicatedLines),
            codeLines: plus(target.duplication?.codeLines, source.duplication.codeLines),
        };
    }
    if (source.maintainability) {
        target.maintainability = addMaintainability(target.maintainability, source.maintainability);
    }
}
export function addMaintainability(left = { smells: 0, effortMinutes: 0 }, right) {
    return { smells: left.smells + right.smells, effortMinutes: left.effortMinutes === null || right.effortMinutes === null
            ? null : left.effortMinutes + right.effortMinutes };
}
export function plus(left, right) {
    return (left ?? 0) + right;
}
function sumKnown(left, right) {
    return right === null ? left : plus(left, right);
}
export function addComplexity(left, right) {
    if (!right)
        return left;
    if (!left)
        return right;
    const maximum = left.maximum === null ? right.maximum : Math.max(left.maximum, right.maximum ?? left.maximum);
    return { sum: left.sum + right.sum, maximum, measuredFunctions: left.measuredFunctions + right.measuredFunctions };
}
/** Rebuild the values that follow from file rows. The wire retains exceptions from the original projection. */
export function reconstructDirectories(files, catalog = []) {
    const directories = new Map();
    const rollups = new Map();
    for (const file of files) {
        rollUpFile(directories, file);
        if (file.values)
            for (const path of parentDirectories(file.path)) {
                const metrics = rollups.get(path) ?? new Map();
                addFileValues(metrics, file.values);
                rollups.set(path, metrics);
            }
    }
    const indexes = new Map(catalog.map(({ id }, index) => [id, index]));
    for (const [path, directory] of directories) {
        const values = directoryValues(catalog, indexes, rollups.get(path));
        if (Object.keys(values).length)
            directory.values = values;
    }
    return directories;
}
function addFileValues(metrics, values) {
    for (const [key, value] of Object.entries(values)) {
        const metric = Number(key);
        const total = metrics.get(metric) ?? { sum: 0, max: undefined, sawNull: false };
        if (value === null)
            total.sawNull = true;
        else {
            total.sum += value;
            total.max = Math.max(total.max ?? value, value);
        }
        metrics.set(metric, total);
    }
}
function directoryValues(catalog, indexes, rollups) {
    const values = {};
    for (const [index, metric] of catalog.entries()) {
        if (metric.scope === 'repository')
            continue;
        let value;
        if (metric.ratio) {
            const numerator = sumMetric(rollups?.get(indexes.get(metric.ratio.of) ?? -1));
            const denominator = sumMetric(rollups?.get(indexes.get(metric.ratio.over) ?? -1));
            value = denominator && numerator !== null ? numerator / denominator : null;
        }
        else if (metric.aggregate === 'sum')
            value = sumMetric(rollups?.get(index));
        else
            value = metric.aggregate === 'max' ? rollups?.get(index)?.max ?? null : null;
        if (value !== 0)
            values[index] = value;
    }
    return values;
}
function sumMetric(total) {
    if (total?.max !== undefined)
        return total.sum;
    return total?.sawNull ? null : 0;
}
function* parentDirectories(path) {
    do {
        path = path.slice(0, Math.max(0, path.lastIndexOf('/')));
        yield path;
    } while (path !== '');
}
