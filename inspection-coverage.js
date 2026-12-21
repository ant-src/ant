export function compactInspectionCoverage(value) {
    if (value.hits === undefined)
        return value;
    const { covered, uncovered, ...rest } = value;
    const derived = coverageRanges(value.hits);
    return sameRanges(derived.covered, covered) && sameRanges(derived.uncovered, uncovered) ? rest : value;
}
export function restoreInspectionCoverage(value) {
    if (value.covered === undefined && value.uncovered === undefined)
        return { ...value, ...coverageRanges(value.hits) };
    if (value.covered === undefined || value.uncovered === undefined)
        throw new Error('Invalid inspection coverage ranges');
    return value;
}
function sameRanges(left, right) {
    return left.length === right.length && left.every(([first, last], index) => {
        const expected = right[index];
        return first === expected[0] && last === expected[1];
    });
}
/** The hit runs are ordered, but adjacent positive runs can carry different execution counts. */
function coverageRanges(hits) {
    if (!Array.isArray(hits))
        throw new Error('Invalid inspection coverage hits');
    const covered = [];
    const uncovered = [];
    let previous = 0;
    for (const run of hits) {
        if (!Array.isArray(run) || run.length !== 3)
            throw new Error('Invalid inspection coverage hit run');
        const [first, last, count] = run;
        if (!validHit(first) || !validHit(last) || !validHit(count) || first <= previous || last < first) {
            throw new Error('Invalid inspection coverage hit run');
        }
        const ranges = count === 0 ? uncovered : covered;
        const tail = ranges.at(-1);
        if (tail !== undefined && tail[1] + 1 === first)
            ranges[ranges.length - 1] = [tail[0], last];
        else
            ranges.push([first, last]);
        previous = last;
    }
    return { covered, uncovered };
}
function validHit(value) {
    return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;
}
