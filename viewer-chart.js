// Line and bar charts for the viewer. Drawn as SVG at the container's pixel width,
// so labels keep their size on every screen. Colours come from CSS classes and theme tokens.
import { barChart } from './viewer-chart-bars.js?v=7b51beeafd9c7fe8a9cfec9be479a6f0e578e99adc43dd4148ba92c855d1ab70';
import { lineChart } from './viewer-chart-line.js?v=4753c6e9b097a9a6cd9e41d553b3967d8616d599e4305df7ae44b969ff008b23';
import { kindChart } from './viewer-chart-kinds.js?v=e8dfcf5ffc0948367072a4e4e47224d6e3aa49153271777d766da135856d7c4a';
import { plotBottom, plotTop, svgNode } from './viewer-chart-svg.js?v=f5214bf7ced3fce72ef9b6f7ae59d54149264291c465a60226d1e3b6d646d76f';
import { interact } from './viewer-chart-tip.js?v=0af0ab295595db49478eb7f74a46653c6c83dc2f34c63a2a28a3050caf1eb37e';
import { element } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
const observed = new WeakMap();
const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(entries => {
    for (const entry of entries) {
        const record = observed.get(entry.target);
        const width = Math.round(entry.contentRect.width);
        if (!record || width <= 0 || width === record.width)
            continue;
        record.width = width;
        record.draw(width);
    }
});
/** Draws into the container now and again whenever its width changes. */
function mount(container, draw) {
    const width = Math.round(container.clientWidth);
    observed.set(container, { width, draw });
    observer?.observe(container);
    draw(width || 640);
}
function chartHeight(compact) {
    return compact ? 200 : 248;
}
export function renderLineChart(container, points, options) {
    const height = options.height ?? chartHeight(options.compact);
    mount(container, width => draw(container, points, width, height, (svg, layout) => lineChart(svg, layout, points, options)));
}
/** Diverging bars around zero, one per point; a point without a value gets a mark on the zero line. */
export function renderBarChart(container, points, options) {
    mount(container, width => draw(container, points, width, chartHeight(options.compact), (svg, layout) => barChart(svg, layout, points, options)));
}
/** Kinds as step lines on one scale; the points carry the links and hover cards. The summary leads the keyboard help. */
export function renderKindChart(container, points, series, options) {
    mount(container, width => {
        draw(container, points, width, chartHeight(options.compact), (svg, layout) => kindChart(svg, layout, points, series, options));
        const svg = container.querySelector('svg.tc');
        svg?.setAttribute('role', 'group');
        svg?.setAttribute('aria-label', `${options.summary}. ${svg.getAttribute('aria-label') ?? ''}`.trim());
    });
}
function draw(container, points, width, height, body) {
    const layout = { width, height, top: plotTop, plotHeight: height - plotTop - plotBottom, left: 0, plotWidth: 0, xs: [], ys: [] };
    const svg = svgNode('svg', 'tc');
    svg.setAttribute('width', String(width));
    svg.setAttribute('height', String(height));
    svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
    body(svg, layout);
    const tip = element('div', 'tc-tip');
    tip.hidden = true;
    tip.setAttribute('aria-hidden', 'true');
    container.classList.add('chart-interactive');
    container.replaceChildren(svg, tip);
    interact(svg, tip, layout, points);
}
