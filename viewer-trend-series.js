import { renderLineChart } from './viewer-chart.js?v=dec16cc252048e511d3913c0173be2ae12e3fec8d4038d6932aae9ae70c45c75';
import { element, store, stored } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { formatMetric, isPercent, labelOf } from './viewer-metrics.js?v=ca4297acac048174add2c1c460ef459c8c1fb38b593e8a9918d5254868fb959d';
import { trendValue } from './viewer-trend-data.js?v=1f10bd29d4a66762119237ac4dda0d80e386773b4fdb313f8100c9ae4230ea65';
import { seriesPoints, tickUnit, trendLegend } from './viewer-trend-points.js?v=0287779e80d2817437430a59dfe25d75c6dbaa7255db25066783c6b165a138b7';
/** The measure drawn beside a series as a grey line on its own scale: the time behind the ratio, the lines behind the share. */
export const companions = { debt: 'effort', coverage: 'uncovered-lines', 'code-lines': 'commits' };
const hiddenKey = 'repometry.hidden-series';
let hiddenSeries;
/** The lines switched off in the key, remembered for this viewer. */
function hidden() {
    if (hiddenSeries)
        return hiddenSeries;
    try {
        hiddenSeries = new Set(JSON.parse(stored(() => localStorage, hiddenKey) ?? '[]'));
    }
    catch {
        hiddenSeries = new Set();
    }
    return hiddenSeries;
}
const profileKey = 'repometry.profile-lines';
/** Whether the dashed lines at profile changes are drawn: off until the viewer switches them on, on both tabs. */
export function profileLines() {
    return stored(() => localStorage, profileKey) === 'on';
}
function remember() {
    store(() => localStorage, hiddenKey, JSON.stringify([...hidden()]));
}
/** The card under the pointer names the grey series too. */
function withCompanion(points, second, pair) {
    return points.map((entry, index) => {
        const value = second[index];
        if (value == null)
            return entry;
        return { ...entry, tip: { ...entry.tip, notes: [`${labelOf(pair)}: ${formatMetric(value, pair)}`, ...entry.tip.notes] } };
    });
}
/** One entry of the key: pressed while its line shows; the one line left stays, since a chart of nothing says nothing. */
function keyItem(series, kind, on, alone, toggle) {
    const item = document.createElement('button');
    item.type = 'button';
    item.className = `trend-key-item trend-key-${kind}`;
    item.textContent = labelOf(series);
    item.setAttribute('aria-pressed', String(on));
    item.disabled = on && alone;
    item.addEventListener('click', toggle);
    return item;
}
/**
 * The key's entry for the dashed lines at profile changes: a dashed swatch, struck through while they are off. The key
 * is drawn anew on a click, and the new switch takes the focus.
 */
export function profileSwitch(on, redraw) {
    const item = document.createElement('button');
    item.type = 'button';
    item.className = 'trend-key-item trend-key-profile';
    item.textContent = 'Profile changes';
    // The swatch is the key's own bar, painted as dashes.
    item.style.setProperty('--series', 'repeating-linear-gradient(90deg, var(--muted) 0 4px, transparent 4px 7px)');
    item.setAttribute('aria-pressed', String(on));
    item.addEventListener('click', () => {
        store(() => localStorage, profileKey, on ? 'off' : 'on');
        const key = item.parentElement;
        redraw();
        key?.querySelector('.trend-key-profile')?.focus();
    });
    return item;
}
function emptySeries(chart) {
    chart.replaceChildren(element('p', 'detail empty', 'No measurements for this series in the shown inspections.'));
}
/**
 * A series with its companion, as the Overview draws it: the series in ink on the left scale, the companion in grey on
 * the right, and a key whose entries switch each line on and off. The last line shown cannot be switched off; with one
 * left it takes the left scale. The choice is remembered for this viewer. Returns whether anything was drawn.
 */
export function renderSeries(view, options) {
    const { chart, key, note, data, shown, metric, selected, link } = view;
    const pair = companions[metric];
    const second = pair ? shown.map(report => trendValue(data, report, pair)) : [];
    // A companion earns its line only once it can draw one, that is, from two measurements on.
    const paired = pair !== undefined && second.filter(item => item !== null).length >= 2;
    const main = seriesPoints(data, shown, metric, selected, link);
    const hasData = main.some(entry => entry.value !== null) || (paired && second.some(item => item !== null));
    const changes = main.some(entry => entry.boundary);
    function draw() {
        const lines = profileLines();
        const showMain = !paired || !hidden().has(metric);
        const showSecond = paired && !hidden().has(pair);
        const both = showMain && showSecond;
        const lead = showMain ? metric : pair;
        const base = showMain ? main : seriesPoints(data, shown, pair, selected, link);
        const points = both ? withCompanion(base, second, pair) : base;
        chart.classList.toggle('chart-companion-only', !showMain);
        if (points.some(entry => entry.value !== null)) {
            renderLineChart(chart, points, { format: number => formatMetric(number, lead), ratio: isPercent(lead), compact: options.compact,
                height: options.height, tickUnit: tickUnit(points.map(entry => entry.value), lead), labelCurrent: options.labelCurrent ?? true, boundaries: lines,
                secondary: both ? { values: second, format: number => formatMetric(number, pair), tickUnit: tickUnit(second, pair) } : undefined });
        }
        else
            emptySeries(chart);
        if (note) {
            const text = trendLegend(main, lines);
            note.textContent = text;
            note.hidden = text === '';
        }
        key.hidden = !paired && !changes;
        const items = paired ? [[metric, 'main', showMain], [pair, 'second', showSecond]].map(([series, kind, on]) => keyItem(series, kind, on, !both, () => {
            if (on)
                hidden().add(series);
            else
                hidden().delete(series);
            remember();
            draw();
            key.querySelector(`.trend-key-${kind}`)?.focus();
        })) : [];
        if (changes)
            items.push(profileSwitch(lines, draw));
        key.replaceChildren(...items);
    }
    if (hasData)
        draw();
    else {
        chart.replaceChildren();
        key.hidden = true;
    }
    return hasData;
}
