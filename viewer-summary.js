import { packJson, unpackJson } from './compact-json.js?v=24eb9d730f40d1071a5aba9bce38160c079d815ae01e693ef3ba64d80f515bd4';
import { summarySchema } from './summary-model.js?v=1e3682ec4c1e5d727491683d526f81058f7e382b0eb43d3f8dfa5d1ab2321acd';
export const viewerSummarySchema = 'urn:repometry:schema:viewer-summary:2';
export function encodeViewerSummary({ commits, ...header }) {
    const authors = [];
    const indexes = new Map();
    const rows = commits.map(({ author, ...row }) => {
        if (author === undefined)
            return row;
        const key = JSON.stringify(author);
        let position = indexes.get(key);
        if (position === undefined) {
            position = authors.length;
            authors.push(author);
            indexes.set(key, position);
        }
        return { ...row, author: position };
    });
    return packJson({ ...header, schema: viewerSummarySchema, authors, commits: rows });
}
export function decodeViewerSummary(value) {
    try {
        const data = unpackJson(value);
        if (!record(data) || data.schema !== viewerSummarySchema)
            return data;
        const { authors, commits, ...header } = data;
        if (!Array.isArray(authors) || !Array.isArray(commits) || !authors.every(author => record(author) && typeof author.name === 'string' && (author.email === undefined || typeof author.email === 'string'))) {
            return undefined;
        }
        const rows = commits.map(row => decodeAuthor(row, authors));
        return rows.includes(undefined) ? undefined : { ...header, schema: summarySchema, commits: rows };
    }
    catch {
        return undefined;
    }
}
function decodeAuthor(row, authors) {
    if (!record(row))
        return undefined;
    if (row.author === undefined)
        return row;
    if (typeof row.author !== 'number' || !Number.isSafeInteger(row.author) || row.author < 0 || row.author >= authors.length)
        return undefined;
    return { ...row, author: authors[row.author] };
}
function record(value) {
    return typeof value === 'object' && value !== null && !Array.isArray(value);
}
