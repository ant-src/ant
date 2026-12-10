import { copyIcon, copyOnClick } from './viewer-copy.js?v=92f370a13601c2a3c05d3b9dee3986b7f8403dd3c3a91a4bfc690290812dcbdc';
import { count, element } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { asidePanel } from './viewer-file-aside.js?v=54fdae1920a7c3dd9bf91d9d43c4331872b3c2353098a2a278b9d6290c9ac11a';
import { coverageGrade, findingGrade, securityGrades, securityRisks } from './viewer-metrics.js?v=ca4297acac048174add2c1c460ef459c8c1fb38b593e8a9918d5254868fb959d';
/** The badge picked last, kept while the viewer stays open, out of the URL and out of storage. */
let picked = 'repometry';
const findingSteps = securityGrades.map((grade, index) => [grade, securityRisks[index]]);
/** The worst of the measured grades, as the repometry badge reads; null when none was measured. */
function lowest(grades) {
    const measured = grades.filter((grade) => grade !== null);
    return measured.length ? securityGrades[Math.max(...measured.map(grade => securityGrades.indexOf(grade)))] : null;
}
function areas({ report, quality, context }) {
    const lines = report.lineCoverage;
    const chapters = [
        { name: 'maintainability', label: 'Maintainability', steps: [['A', '<5%'], ['B', '<10%'], ['C', '<20%'], ['D', '<50%'], ['F', '50%+']],
            grade: quality?.maintainability?.grade ?? null, missing: 'This inspection could not be graded, so the badge reads a dash.' },
        { name: 'coverage', label: 'Coverage', steps: [['A', '90%+'], ['B', '80%+'], ['C', '70%+'], ['D', '60%+'], ['F', '<60%']],
            grade: lines && lines.total > 0 ? coverageGrade(lines.covered / lines.total) : null,
            missing: 'No coverage report, so the badge reads a dash.' },
        { name: 'security', label: 'Security', steps: findingSteps, grade: context?.security ? findingGrade(context.security) : null,
            missing: 'No scanner report, so the badge reads a dash.' },
        { name: 'legal', label: 'Legal', steps: findingSteps, grade: quality?.legal?.grade ?? null,
            missing: 'No lockfile or license check, so the badge reads a dash.' },
    ];
    return [{ name: 'repometry', label: 'Repometry', steps: [], grade: lowest(chapters.map(area => area.grade)),
            missing: 'No chapter was measured, so the badge reads a dash.' }, ...chapters];
}
/** The scale as one strip in the grade colours, the latest inspection's grade at full strength. */
function scale(steps, current) {
    const box = element('div', 'profile-scale');
    const strip = element('div', 'profile-scale-strip');
    const words = element('div', 'profile-scale-words');
    for (const [grade, range] of steps) {
        const segment = element('span', 'profile-scale-grade', grade);
        segment.dataset.grade = grade;
        if (grade === current)
            segment.setAttribute('aria-current', 'true');
        strip.append(segment);
        words.append(element('span', '', range));
    }
    box.append(strip, words);
    return box;
}
/** Copies the snippet; without clipboard access the snippet is selected, ready for the copy shortcut. */
function copyButton(label, text) {
    const button = element('button', 'fx-copy profile-copy');
    button.type = 'button';
    button.title = label;
    button.setAttribute('aria-label', label);
    button.append(copyIcon());
    copyOnClick(button, () => text.textContent ?? '', {
        copied: () => undefined,
        reset: () => undefined,
        refused: () => getSelection()?.selectAllChildren(text),
    });
    return button;
}
/** Both snippets at once, Markdown for a README and HTML for anything else. */
function snippets(area) {
    const url = new URL(`./${area.name}.svg`, location.href).href;
    // A chapter's badge opens its own Overview tab; the repometry badge opens the report as it is.
    const home = new URL(area.name === 'repometry' ? './' : `./#overview?area=${area.name}`, location.href).href;
    const formats = [
        ['Markdown', `[![${area.label}](${url})](${home})`],
        ['HTML', `<a href="${home}"><img src="${url}" alt="${area.label}"></a>`],
    ];
    return formats.map(([format, snippet]) => {
        const block = element('div', 'profile-snippet-block');
        const box = element('div', 'profile-snippet');
        const text = element('code', '', snippet);
        box.append(text, copyButton(`Copy the ${area.label.toLowerCase()} badge as ${format}`, text));
        block.append(element('h4', '', format), box);
        return block;
    });
}
/** The picked badge: what it grades by, why it reads a dash if it does, and its snippets. */
function details(area, debt) {
    const parts = [element('h3', '', area.label)];
    if (area.name === 'repometry')
        parts.push(element('p', 'fx-note', 'The lowest grade of the measured chapters.'));
    else
        parts.push(scale(area.steps, area.grade));
    // The ratio the maintainability scale grades, said under that scale alone.
    if (area.name === 'maintainability')
        parts.push(element('p', 'fx-note', debt));
    if (area.grade === null && area.name !== 'repometry')
        parts.push(element('p', 'fx-note', area.missing));
    return [...parts, ...snippets(area)];
}
/** How the maintainability grade's ratio is made: remediation time over the time the debt model gives the code. */
function debtNote(model) {
    if (!model)
        return 'Debt ratio: remediation time over the estimated time to write the code.';
    const name = model.name === 'basic-cocomo-organic' ? 'basic COCOMO (organic)' : model.name;
    return `Debt ratio: remediation time over the time to write the code, by ${name}: ${model.scale} × KLOC^${model.exponent} person-months of ${count(Math.round(model.minutesPerPersonMonth / 60))} hours.`;
}
/** Every badge at once, as a README shows them; the badges pick the view below: the picked one's scale and the snippets that embed it. */
export function badges(latest, inspection) {
    const { aside: panel } = asidePanel('Badges', 'Badges', 'fx-aside profile-aside');
    const all = areas(latest);
    const debt = debtNote(inspection?.profile?.debtModel);
    const strip = element('div', 'profile-badge-tabs');
    strip.setAttribute('role', 'tablist');
    strip.setAttribute('aria-label', 'Badges');
    const body = element('section', 'fx-aside-section profile-badge-area');
    body.id = 'profile-badge-panel';
    body.setAttribute('role', 'tabpanel');
    const rows = all.map(area => {
        const tab = element('button', 'profile-badge-tab');
        tab.type = 'button';
        tab.id = `profile-badge-${area.name}`;
        tab.title = area.label;
        tab.setAttribute('role', 'tab');
        tab.setAttribute('aria-controls', body.id);
        const image = element('img', 'profile-badge');
        image.src = `./${area.name}.svg`;
        image.alt = area.grade ? `${area.label}: ${area.grade}` : `${area.label}: not measured`;
        image.height = 20;
        tab.append(image);
        tab.addEventListener('click', () => pick(area.name));
        return tab;
    });
    strip.append(...rows);
    // Arrow keys move between the badges, as between any tabs; Home and End jump to the ends.
    strip.addEventListener('keydown', event => {
        const at = all.findIndex(area => area.name === picked);
        const next = event.key === 'ArrowRight' ? at + 1 : event.key === 'ArrowLeft' ? at - 1 : event.key === 'Home' ? 0
            : event.key === 'End' ? all.length - 1 : null;
        if (next === null)
            return;
        event.preventDefault();
        pick(all[(next + all.length) % all.length].name);
        rows[all.findIndex(area => area.name === picked)].focus();
    });
    function pick(name) {
        picked = name;
        for (const [index, row] of rows.entries()) {
            const selected = all[index].name === name;
            row.setAttribute('aria-selected', String(selected));
            row.tabIndex = selected ? 0 : -1;
        }
        body.setAttribute('aria-labelledby', `profile-badge-${name}`);
        body.replaceChildren(...details(all.find(area => area.name === name), debt));
    }
    pick(picked);
    panel.append(strip, body);
    // The footnote closes the sidebar: what every badge shows.
    panel.append(element('p', 'fx-note profile-badge-note', 'Badges show the latest inspection; their links work once the report is hosted.'));
    return panel;
}
