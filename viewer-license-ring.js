import { count, element, percent, svgElement } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { fullCircle, innerRadius, outerRadius, sectorPath, startAngle } from './viewer-map-shape.js?v=d1349bba99b4861596f5609fd5da863bdadf17b473fba329cde439efc74914f5';
import { licenseKinds } from './viewer-trend-data.js?v=1f10bd29d4a66762119237ac4dda0d80e386773b4fdb313f8100c9ae4230ea65';
/** A ring's wedge in a band of the panel's palette, named on hover. */
export function wedge(outline, band, title) {
    const group = svgElement('g');
    group.setAttribute('class', 'fx-wedge license-wedge');
    const path = svgElement('path');
    path.setAttribute('d', outline);
    path.setAttribute('data-band', band);
    group.append(path);
    if (title) {
        const tip = svgElement('title');
        tip.textContent = title;
        group.append(tip);
    }
    return group;
}
/** The code map's canvas, for a ring drawn in its place. */
export function ringCanvas() {
    const svg = svgElement('svg');
    svg.setAttribute('class', 'fx-sunburst-chart');
    svg.setAttribute('viewBox', '0 0 400 400');
    svg.setAttribute('aria-hidden', 'true');
    return svg;
}
/** The parts in turn round a ring the size of the code map's, each as wide as its share; without any, the map's grey ring. */
export function ringWedges(parts) {
    const total = parts.reduce((sum, part) => sum + part.amount, 0);
    if (!total)
        return [wedge(sectorPath(innerRadius, outerRadius, startAngle, startAngle + fullCircle), 'none')];
    let start = startAngle;
    return parts.map(({ amount, band, title, fill }) => {
        const end = start + amount / total * fullCircle;
        const piece = wedge(sectorPath(innerRadius, outerRadius, start, end), band, title);
        if (fill)
            piece.querySelector('path').style.fill = fill;
        start = end;
        return piece;
    });
}
/**
 * The checked dependencies by license kind, framed like the compact code map so the column keeps its shape from tab
 * to tab: the switch's row, a wedge per license kind, and the legend where the map's readout stands.
 */
export function licenseRing(legal) {
    const panel = element('section', 'fx-sunburst fx-sunburst-compact license-map');
    panel.dataset.palette = 'grade';
    const counts = legal?.licenseKinds;
    const sum = counts ? counts.osi + counts.other + counts.unknown : 0;
    panel.setAttribute('aria-label', counts
        ? `Dependencies by license: ${licenseKinds.map(({ kind, name }) => `${name} ${count(counts[kind])}`).join(', ')}.`
        : 'No license data for this commit.');
    const svg = ringCanvas();
    svg.append(...ringWedges(counts ? licenseKinds.filter(({ kind }) => counts[kind] > 0).map(({ kind, name, band }) => ({ amount: counts[kind], band, title: `${name} · ${count(counts[kind])} · ${percent(counts[kind] / sum)}` })) : []));
    const legend = element('dl', 'fx-map-summary license-legend');
    if (counts) {
        for (const { kind, name, band } of licenseKinds) {
            const row = element('div');
            row.dataset.kind = kind;
            if (sum > 0)
                row.title = percent(counts[kind] / sum);
            const term = element('dt');
            const swatch = element('span', 'license-swatch');
            swatch.dataset.band = band;
            term.append(swatch, name);
            row.append(term, element('dd', '', count(counts[kind])));
            legend.append(row);
        }
    }
    panel.append(element('div', 'fx-map-heading'), svg, legend);
    return panel;
}
