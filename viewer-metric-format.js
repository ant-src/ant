// How a registry metric reads: its values formatted by unit, its changes, its sort order and its colour bands.
import { count, percent } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
const decimal = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 });
/** Remediation time in hours and minutes: 45 min, 2 h, 3 h 20 min. */
export function duration(minutes) {
    const rounded = Math.round(minutes);
    if (rounded < 60)
        return `${count(rounded)} min`;
    const hours = Math.floor(rounded / 60);
    const rest = rounded % 60;
    return rest ? `${count(hours)} h ${count(rest)} min` : `${count(hours)} h`;
}
const writers = {
    ratio: percent,
    minutes: duration,
    count,
};
export function format(spec, value) {
    return value === null ? '—' : writers[spec.descriptor.unit](value);
}
/** How large a change is: percentage points for a ratio, time for minutes, a count otherwise. */
const magnitudes = { ...writers, ratio: size => `${decimal.format(size)} pp` };
/** The signed change between two values: percentage points for a ratio, coloured only where the metric has a better. */
export function difference(spec, value, before) {
    const { unit, better } = spec.descriptor;
    const raw = unit === 'ratio' ? (value - before) * 100 : value - before;
    const rounded = unit === 'ratio' ? Math.round(raw * 10) / 10 : Math.round(raw);
    if (rounded === 0)
        return { text: 'No change', direction: 'same' };
    const improved = (better === 'lower') === (rounded < 0);
    const direction = better === 'none' ? 'neutral' : improved ? 'better' : 'worse';
    return { text: `${rounded > 0 ? '+' : '−'}${magnitudes[unit](Math.abs(rounded))}`, direction };
}
/** The first click on a column sorts worst first. */
export function firstSortAscending(spec) {
    return spec.descriptor.better === 'higher';
}
/** Missing values sort last in both directions. */
export function compareValues(ascending) {
    return (a, b) => {
        if (a === null || b === null)
            return Number(a === null) - Number(b === null);
        return ascending ? a - b : b - a;
    };
}
/** The colour scale: heat where the metric has a better, so the worst is always red; neutral greys where it has none. */
export function bandScale(spec) {
    return spec.descriptor.better === 'none' ? 'neutral' : 'heat';
}
/** The band of a value against fixed limits; a limit belongs to the better side. */
function fixedStep(limits, value, higher) {
    const index = limits.findIndex(limit => higher ? value < limit : value <= limit);
    return index < 0 ? limits.length : index;
}
/**
 * One of five bands, 0 best to 4 worst. Fixed by the descriptor's limits where it has them; otherwise relative to the
 * highest value shown. A metric where higher is better turns the scale round. A limit belongs to the better side: at
 * most 5 is the best complexity band, 90% is already the best coverage band.
 */
export function bandOf(spec, value, highest) {
    const limits = spec.descriptor.bands;
    const higher = spec.descriptor.better === 'higher';
    const relative = highest > 0 ? Math.min(4, Math.floor(value / highest * 5)) : 0;
    const step = limits ? fixedStep(limits, value, higher) : relative;
    return higher ? 4 - step : step;
}
const labels = { ...writers, ratio: value => `${+(value * 100).toFixed(1)}%` };
/** Counts step by whole numbers: ≤5, 6–10 … 51+. */
function countRanges(limits, show) {
    return [`≤${show(limits[0])}`, ...limits.slice(1).map((limit, index) => `${show(limits[index] + 1)}–${show(limit)}`), `${show(limits[3] + 1)}+`];
}
/** Ratios and times run from limit to limit: <5%, 5–15% … 50%+; a ratio's range names its unit once. */
function spanRanges(limits, show, unit) {
    const low = unit === 'ratio' ? (value) => show(value).replace(/%$/, '') : show;
    return [`<${show(limits[0])}`, ...limits.slice(1).map((limit, index) => `${low(limits[index])}–${show(limit)}`), `${show(limits[3])}+`];
}
/** The legend's words, best band first; null where the bands are relative and the legend reads Lower … Higher. */
export function bandLabels(spec) {
    const limits = spec.descriptor.bands;
    if (!limits)
        return null;
    const unit = spec.descriptor.unit;
    const ranges = unit === 'count' ? countRanges(limits, labels[unit]) : spanRanges(limits, labels[unit], unit);
    return spec.descriptor.better === 'higher' ? ranges.reverse() : ranges;
}
/** A size in bytes, in binary units named the way code hosts name them: 512 B, 4.8 KB, 340 KB, 1.2 MB. */
export function size(bytes) {
    if (bytes === null || bytes === undefined)
        return '—';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let value = bytes;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit++;
    }
    // Below ten of a unit one decimal tells sizes apart; above it, whole units read faster.
    const shown = unit === 0 ? Math.round(value) : value < 10 ? Math.round(value * 10) / 10 : Math.round(value);
    if (shown >= 1024 && unit < units.length - 1)
        return `1 ${units[unit + 1]}`;
    return `${shown.toLocaleString(undefined, { maximumFractionDigits: 1 })} ${units[unit]}`;
}
