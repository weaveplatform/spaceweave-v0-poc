export const BUILT_IN_COLLECTIONS = [
  { id: 'overview', name: 'Overview' },
  { id: 'metrics', name: 'Metrics' },
  { id: 'dora', name: 'DORA' },
];

export const DORA_METRICS = [
  ['Change lead time', 'Time from a code commit to its deployment in production.'],
  ['Deployment frequency', 'How often changes are deployed to production.'],
  ['Failed deployment recovery time', 'Time to restore service after a failed deployment.'],
  ['Change fail rate', 'Share of production deployments that require immediate intervention.'],
];

export function dashboardCollection(id, custom) {
  return [...BUILT_IN_COLLECTIONS, ...custom].find((item) => item.id === id) ?? BUILT_IN_COLLECTIONS[0];
}

export function readDashboardCollections(raw, cardIds) {
  try {
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const seen = new Set();
    return parsed.flatMap((item) => {
      if (!item || typeof item.id !== 'string' || !/^custom-[a-z0-9-]+$/i.test(item.id) || seen.has(item.id)
          || typeof item.name !== 'string' || !item.name.trim() || ![1, 2].includes(item.columns) || !Array.isArray(item.cards)) return [];
      const included = new Set();
      const cards = item.cards.filter((card) => {
        if (!card || !cardIds.includes(card.cardId) || included.has(card.cardId) || typeof card.visible !== 'boolean'
            || !Number.isInteger(card.column) || card.column < 1 || card.column > item.columns) return false;
        included.add(card.cardId);
        return true;
      });
      seen.add(item.id);
      return [{ id: item.id, name: item.name.trim(), columns: item.columns, cards }];
    });
  } catch {
    return [];
  }
}

export function checkCollectionName(name, collections, id) {
  const trimmed = name.trim().toLowerCase();
  if (!trimmed) return 'Enter a collection name.';
  if ([...BUILT_IN_COLLECTIONS, ...collections].some((item) => item.id !== id && item.name.toLowerCase() === trimmed)) {
    return 'A collection with that name already exists.';
  }
  return '';
}

export function metricBars(buckets) {
  const greatest = Math.max(0, ...buckets.map(({ count }) => count));
  return buckets.map((bucket) => ({ ...bucket, fill: greatest ? bucket.count / greatest * 100 : 0 }));
}
