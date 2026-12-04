// The viewer's data: the repository summary, which lists every inspected commit, and each commit's inspection on demand.
import { inspectionDecoder } from './inspection-delta.js?v=89841457e1c437e7dd3a3e7e70909291b407e44b116fb0d29dbcde8719664cf5';
import { decodeViewerSummary } from './viewer-summary.js?v=60e90ca0cb37a89dcec0e10ce4e030f6a3cb97e38f11324081567f845f59fe41';
import { summarySchema } from './summary-model.js?v=1e3682ec4c1e5d727491683d526f81058f7e382b0eb43d3f8dfa5d1ab2321acd';
import { sourceLocator } from './viewer-source.js?v=72ff9aabc797751938002621bac03fae535a5c7b5e67e21d3efa9fc4332571ba';
const shaPattern = /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/;
export class ViewerSummaryChanged extends Error {
    constructor() {
        super('The repository summary changed');
        this.name = 'ViewerSummaryChanged';
    }
}
export async function loadViewerData(mode) {
    const summary = await readSummary();
    const details = new Map(summary.commits.map(commit => [commit.sha, commit.detail]));
    const sources = sourceLocator(summary.sources);
    const decode = inspectionDecoder(async (path) => {
        const response = await fetch(`./${path}`);
        return response.ok ? response.text() : undefined;
    });
    function readInspection(path, sha) {
        const prefix = `${mode === 'local' ? 'inspection' : 'details'}/${sha}-`;
        if (!path.startsWith(prefix) || !/^[a-f0-9]{64}\.json$/.test(path.slice(prefix.length)))
            return Promise.resolve(null);
        return decode(path).catch(() => null);
    }
    return {
        reports: summary.commits,
        quality: Object.fromEntries(summary.commits.map(commit => [commit.sha, commit.quality])),
        context: Object.fromEntries(summary.commits.map(commit => [commit.sha, {
                exclusions: null, boundary: commit.profileBoundary ?? null, security: commit.counts?.security,
            }])),
        counts: Object.fromEntries(summary.commits.map(commit => [commit.sha, commit.counts])),
        pullReviewCount: summary.pullReviewCount ?? 0,
        ...(Array.isArray(summary.metrics) ? { metrics: summary.metrics } : {}),
        ...(sources ? { sources } : {}),
        ...(typeof summary.source?.branch === 'string' && summary.source.branch.trim() ? { branch: summary.source.branch.trim() } : {}),
        async loadDetails(sha) {
            const path = details.get(sha);
            if (path === undefined)
                return null;
            const asset = await readInspection(path, sha);
            if (asset)
                return asset;
            const next = await readSummary('reload').catch(() => null);
            if (!next)
                return null;
            if (next.commits.find(commit => commit.sha === sha)?.detail !== path)
                throw new ViewerSummaryChanged();
            return readInspection(path, sha);
        },
    };
}
async function readSummary(cache) {
    const response = await fetch('./summary.json?v=dee1340d2126d17d3178aa2aa6ea2e5f325e67176778aed060c01de43d523ffc', { cache });
    if (!response.ok)
        throw new Error('Could not load the repository summary');
    const data = decodeViewerSummary(await response.json());
    if (data?.schema !== summarySchema || !Array.isArray(data.commits)
        || data.commits.some(commit => !shaPattern.test(commit.sha) || !commit.quality))
        throw new Error('Unsupported repository summary');
    return data;
}
