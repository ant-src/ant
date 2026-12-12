// A few counts on one scale, one step line per kind, each in its own colour, on the line chart's axes and markers.
import { pointLink, segments, stepPath } from './viewer-chart-points.js?v=f0211161edec4ddecb0578a8a7ea04329e53ea8ae1c0ee6da16583d153c1dde4';
import { yAxis } from './viewer-chart-scale.js?v=b9b7028f054075955e0c00d53c97dbf30cafa3de1845f799c7c9129aba6cedb1';
import { svgNode } from './viewer-chart-svg.js?v=f5214bf7ced3fce72ef9b6f7ae59d54149264291c465a60226d1e3b6d646d76f';
import { placeX } from './viewer-chart-x.js?v=993ad443e73fe528e671ccdf59ada66cbdc542868dd0e450f99c1de8a27917b8';
/** A kind's line as the line chart draws one: steps through its measurements, nothing before the first. */
export function kindPath(values, x, y) {
    return segments(values).map(segment => stepPath(segment, index => values[index], x, y)).join('');
}
/**
 * Every kind as its own step line on one scale from zero, no fill and no stacking; an inspection without license data
 * is a gap. Dots follow the line chart's rule, so a kind measured once still shows; the selected inspection's are filled.
 * The points carry the links and the hover cards; there is no hover dot, since there is no single line for it to sit on.
 */
export function kindChart(svg, layout, points, series, { format, compact }) {
    svg.classList.add('tc-kinds');
    const measured = series.flatMap(kind => kind.values.filter((value) => value !== null));
    const y = yAxis(svg, layout, { values: measured, ratio: false, count: compact ? 3 : 4, format, tickUnit: 1, zero: true });
    placeX(svg, layout, points);
    const x = (index) => layout.xs[index];
    for (const kind of series) {
        const d = kindPath(kind.values, x, y);
        if (!d)
            continue;
        const line = svgNode('path', 'tc-line tc-kind-line');
        line.setAttribute('data-band', kind.band);
        line.setAttribute('d', d);
        svg.append(line);
    }
    layout.ys = points.map(() => null);
    // As on the line chart: a dot per inspection only while the inspections are few and apart; otherwise the selected
    // one, the last one, and a kind's lone measurement, which has no line to show it.
    const sparse = points.length <= 12 && layout.xs.every((at, index) => index === 0 || at - layout.xs[index - 1] >= 24);
    const last = points.length - 1;
    for (const [index, point] of points.entries()) {
        const present = series.filter(kind => kind.values[index] != null
            && (sparse || point.current || index === last || kind.values.filter(value => value !== null).length < 2));
        if (!present.length)
            continue;
        const link = pointLink(point, index);
        for (const kind of present) {
            const dot = svgNode('circle', `tc-dot tc-kind-dot${point.current ? ' tc-dot-current' : ''}`);
            dot.setAttribute('data-band', kind.band);
            dot.setAttribute('cx', x(index).toFixed(1));
            dot.setAttribute('cy', y(kind.values[index]).toFixed(1));
            dot.setAttribute('r', point.current ? '5' : '3.5');
            link.append(dot);
        }
        svg.append(link);
    }
}
