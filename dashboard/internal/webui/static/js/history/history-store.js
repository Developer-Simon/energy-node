// dashboard/internal/webui/static/js/history/history-store.js
// IndexedDB-Speicherschicht der Verlaufs-Historie. Version 2 loest die
// Version-1-Struktur ab, die den Zeitstempel als ISO-String im keyPath
// fuehrte und bei jedem Schreibvorgang den gesamten Store per Cursor nach
// abgelaufenen Saetzen durchsuchte. Beides traegt keine grossen Datenmengen:
// erst ein numerischer Zeitstempel erlaubt IDBKeyRange-Bereichsabfragen und
// -loeschungen, und erst die drei Stufen halten den Umfang beherrschbar.
//
// Version 1 wird nicht migriert, sondern verworfen - sie hielt hoechstens
// sechs Stunden Browser-Daten.
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);

  const databaseName = 'energy-node-dashboard';
  const databaseVersion = 2;

  const TIERS = {raw: 'samples_raw', '1m': 'samples_1m', '5m': 'samples_5m'};
  const META_STORE = 'meta';

  // Geschaetzte Kosten eines Satzes inklusive Index-Overhead, einmal auf der
  // Zielplattform ausgemessen. Sie sind der Regler fuer den Speichermodus:
  // navigator.storage.estimate() liefert nur den Verbrauch des gesamten
  // Origins, grob gerundet, und taugt deshalb nicht zum Regeln - wohl aber
  // als angezeigte Gegenprobe. Aendert sich die Satzform, muessen diese
  // beiden Zahlen neu gemessen werden.
  const ROW_BYTES_RAW = 120;
  const ROW_BYTES_ROLLUP = 160;

  let databasePromise = null;

  const open = () => {
    if (databasePromise) return databasePromise;
    databasePromise = new Promise((resolve, reject) => {
      const request = window.indexedDB.open(databaseName, databaseVersion);
      request.onupgradeneeded = () => {
        const database = request.result;
        // Version 1 hiess "energy-samples" und ist unbrauchbar geworden.
        if (database.objectStoreNames.contains('energy-samples')) database.deleteObjectStore('energy-samples');
        Object.values(TIERS).forEach(name => {
          if (!database.objectStoreNames.contains(name)) database.createObjectStore(name, {keyPath: ['series', 'ts']});
        });
        if (!database.objectStoreNames.contains(META_STORE)) database.createObjectStore(META_STORE, {keyPath: 'key'});
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error || new Error(t('history.store.open_failed')));
    });
    return databasePromise;
  };

  const storeNameFor = tier => {
    const name = TIERS[tier];
    if (!name) throw new Error(t('history.store.unknown_tier', {level: tier}));
    return name;
  };

  const rangeFor = (series, fromTs, toTs) => series === null || series === undefined
    ? window.IDBKeyRange.bound([-Infinity, fromTs], [String.fromCharCode(0xffff), toTs])
    : window.IDBKeyRange.bound([series, fromTs], [series, toTs]);

  // Ein Bereich ueber alle Serien laesst sich mit einem zusammengesetzten
  // keyPath nicht sauber als eine Range ausdruecken - der Bereich
  // [[*, from], [*, to]] enthaelt auch Saetze anderer Serien mit
  // Zeitstempeln ausserhalb. Deshalb laeuft hier ein Cursor.
  //
  // Er fasst aber nicht jeden Satz an, sondern springt: der Schluessel ist
  // [series, ts], innerhalb einer Serie also nach Zeit sortiert. Vor dem
  // Fenster wird auf [series, fromTs] vorgespult, hinter dem Fenster direkt
  // auf die naechste Serie. Ohne diese Spruenge kostete jeder Aufruf einen
  // Durchlauf ueber den GESAMTEN Store - bei sieben Tagen Minutenmitteln
  // fuenfstellig viele Cursor-Schritte, und der Chart liest bei jedem
  // Aufzeichnungstakt neu (siehe announceUpdate() in history-recorder.js).
  const readAllFiltered = (database, tier, fromTs, toTs) => new Promise((resolve, reject) => {
    const rows = [];
    const request = database.transaction(storeNameFor(tier), 'readonly').objectStore(storeNameFor(tier)).openCursor();
    request.onsuccess = () => {
      const cursor = request.result;
      if (!cursor) {
        resolve(rows);
        return;
      }
      const {series, ts} = cursor.value;
      if (ts < fromTs) {
        cursor.continue([series, fromTs]);
        return;
      }
      if (ts > toTs) {
        // [series, Infinity] liegt hinter jedem Zeitstempel DIESER Serie und
        // vor dem ersten Schluessel der naechsten - Arrays werden Element
        // fuer Element verglichen, der Seriennamen bleibt also unangetastet.
        //
        // NICHT series + String.fromCharCode(0xffff) wie in rangeFor(): ist
        // ein Serienname Praefix eines anderen (entity:shelly1 neben
        // entity:shelly11), sortiert 0xffff HINTER dem laengeren Namen, und
        // der Sprung ueberspraenge die ganze Serie.
        cursor.continue([series, Infinity]);
        return;
      }
      rows.push(cursor.value);
      cursor.continue();
    };
    request.onerror = () => reject(request.error || new Error(t('history.store.read_failed')));
  });

  const readRange = async (tier, series, fromTs, toTs) => {
    const database = await open();
    if (series === null || series === undefined) return readAllFiltered(database, tier, fromTs, toTs);
    return new Promise((resolve, reject) => {
      const request = database.transaction(storeNameFor(tier), 'readonly')
        .objectStore(storeNameFor(tier))
        .getAll(rangeFor(series, fromTs, toTs));
      request.onsuccess = () => resolve(request.result || []);
      request.onerror = () => reject(request.error || new Error(t('history.store.read_failed')));
    });
  };

  // Frueheste und spaeteste Zeit einer Stufe im Bereich [fromTs, toTs], ohne
  // einen einzigen Satz zu laden: je Serie nur der erste und der letzte
  // Schluessel (Key-Cursor, vorwaerts und rueckwaerts). Die Serien springt
  // der Cursor wie in seriesOf() an. Null, wenn der Bereich leer ist.
  // Gebraucht von der automatischen Stufenwahl (history-chart.js), die
  // nur wissen muss, wie weit eine Stufe den Zeitraum abdeckt.
  const extent = async (tier, fromTs, toTs) => {
    const database = await open();
    const store = database.transaction(storeNameFor(tier), 'readonly').objectStore(storeNameFor(tier));
    return new Promise((resolve, reject) => {
      let first = null;
      let last = null;
      const failed = () => reject(new Error(t('history.store.read_failed')));
      const edge = (range, direction, done) => {
        const request = store.openKeyCursor(range, direction);
        request.onsuccess = () => done(request.result ? Number(request.result.key[1]) : null);
        request.onerror = failed;
      };
      const seriesCursor = store.openKeyCursor();
      seriesCursor.onsuccess = () => {
        const cursor = seriesCursor.result;
        if (!cursor) {
          resolve(first === null ? null : {first, last});
          return;
        }
        const series = cursor.key[0];
        const range = window.IDBKeyRange.bound([series, fromTs], [series, toTs]);
        edge(range, 'next', low => {
          if (low === null) {
            cursor.continue([series, Infinity]);
            return;
          }
          edge(range, 'prev', high => {
            if (first === null || low < first) first = low;
            if (last === null || high > last) last = high;
            cursor.continue([series, Infinity]);
          });
        });
      };
      seriesCursor.onerror = failed;
    });
  };

  const metaGet = (database, key) => new Promise((resolve, reject) => {
    const request = database.transaction(META_STORE, 'readonly').objectStore(META_STORE).get(key);
    request.onsuccess = () => resolve(request.result ? request.result.value : undefined);
    request.onerror = () => reject(request.error || new Error(t('history.store.meta_read_failed')));
  });

  const meta = async key => metaGet(await open(), key);

  const setMeta = async (key, value) => {
    const database = await open();
    return new Promise((resolve, reject) => {
      const transaction = database.transaction(META_STORE, 'readwrite');
      transaction.objectStore(META_STORE).put({key, value});
      transaction.oncomplete = () => resolve();
      transaction.onerror = () => reject(transaction.error || new Error(t('history.store.meta_write_failed')));
    });
  };

  const bytesUsed = async () => Number(await meta('bytes')) || 0;

  // Zaehlungen abgeschlossener Rasterbuckets, nur im Speicher dieses Tabs.
  // Geschrieben wird ausschliesslich im fuehrenden Tab (Recorder,
  // Verdichtung, Austausch), und nur er fragt die Deckung ab - ein Cache je
  // Tab genuegt also. Gemerkt wird nur bei ausgerichtetem Raster (from ist
  // ein Vielfaches von step, so baut rasterWindow() jedes Raster): dann ist
  // ein Bucket allein durch Stufe, Schrittweite, Serie und
  // floor(ts / step) * step bestimmt, und ein Schreibvorgang weiss, welchen
  // Eintrag er ungueltig macht.
  const coverageCache = new Map();
  const cachedSteps = {};
  // Steigt bei jeder Invalidierung einer Stufe. Eine Zaehlung, waehrend der
  // geschrieben wurde, legt ihre Ergebnisse nicht ab - sie koennten den
  // Stand vor dem Schreiben zeigen.
  const generations = {};

  const cacheKey = (tier, stepMs, series, bucketFrom) => JSON.stringify([tier, stepMs, series, bucketFrom]);

  const bumpGeneration = tier => { generations[tier] = (generations[tier] || 0) + 1; };

  const invalidateKey = (tier, series, ts) => {
    (cachedSteps[tier] || new Set()).forEach(stepMs => {
      coverageCache.delete(cacheKey(tier, stepMs, series, Math.floor(ts / stepMs) * stepMs));
    });
  };

  const invalidateRows = (tier, rows) => {
    bumpGeneration(tier);
    rows.forEach(row => invalidateKey(tier, row.series, row.ts));
  };

  // toTs inklusiv, wie bei deleteRange(). series null heisst alle Serien.
  const invalidateRange = (tier, series, fromTs, toTs) => {
    bumpGeneration(tier);
    coverageCache.forEach((entry, key) => {
      if (entry.tier !== tier) return;
      if (series !== null && series !== undefined && entry.series !== series) return;
      if (entry.bucketFrom <= toTs && entry.bucketFrom + entry.stepMs > fromTs) coverageCache.delete(key);
    });
  };

  // Buckets vor dem Fenster fallen heraus, sonst sammelte ein tagelang
  // offener Tab je Serie und Stunde einen Eintrag mehr.
  const pruneBefore = (tier, stepMs, fromTs) => {
    coverageCache.forEach((entry, key) => {
      if (entry.tier === tier && entry.stepMs === stepMs && entry.bucketFrom < fromTs) coverageCache.delete(key);
    });
  };

  const coverageCacheSize = () => coverageCache.size;

  // Schreibt Saetze und fuehrt das Byte-Konto in derselben Transaktion nach.
  // Nur wirklich neue Schluessel zaehlen: ein erneutes put() auf denselben
  // [series, ts] ersetzt den Satz, belegt aber keinen zusaetzlichen Platz.
  const write = async (tier, rows, bytesPerRow) => {
    if (!rows.length) return;
    const database = await open();
    const name = storeNameFor(tier);
    return new Promise((resolve, reject) => {
      const transaction = database.transaction([name, META_STORE], 'readwrite');
      const target = transaction.objectStore(name);
      const metaStore = transaction.objectStore(META_STORE);
      let added = 0;
      let settled = 0;
      rows.forEach(row => {
        const existing = target.getKey([row.series, row.ts]);
        existing.onsuccess = () => {
          if (existing.result === undefined) added += 1;
          target.put(row);
          settled += 1;
          if (settled === rows.length) {
            const current = metaStore.get('bytes');
            current.onsuccess = () => {
              const value = (current.result ? Number(current.result.value) : 0) + added * bytesPerRow;
              metaStore.put({key: 'bytes', value});
            };
          }
        };
      });
      transaction.oncomplete = () => {
        invalidateRows(tier, rows);
        resolve();
      };
      transaction.onerror = () => reject(transaction.error || new Error(t('history.store.write_failed')));
      transaction.onabort = () => reject(transaction.error || new Error(t('history.store.write_failed')));
    });
  };

  const writeRaw = rows => write('raw', rows, ROW_BYTES_RAW);
  const writeRollup = (tier, rows) => write(tier, rows, ROW_BYTES_ROLLUP);

  const deleteRange = async (tier, series, fromTs, toTs) => {
    const database = await open();
    const name = storeNameFor(tier);
    const bytesPerRow = tier === 'raw' ? ROW_BYTES_RAW : ROW_BYTES_ROLLUP;
    return new Promise((resolve, reject) => {
      const transaction = database.transaction([name, META_STORE], 'readwrite');
      const target = transaction.objectStore(name);
      const metaStore = transaction.objectStore(META_STORE);
      let removed = 0;
      const cursorRequest = series === null || series === undefined
        ? target.openCursor()
        : target.openCursor(rangeFor(series, fromTs, toTs));
      cursorRequest.onsuccess = () => {
        const cursor = cursorRequest.result;
        if (cursor) {
          if (cursor.value.ts >= fromTs && cursor.value.ts <= toTs) {
            cursor.delete();
            removed += 1;
          }
          cursor.continue();
          return;
        }
        const current = metaStore.get('bytes');
        current.onsuccess = () => {
          const value = Math.max(0, (current.result ? Number(current.result.value) : 0) - removed * bytesPerRow);
          metaStore.put({key: 'bytes', value});
        };
      };
      transaction.oncomplete = () => {
        invalidateRange(tier, series, fromTs, toTs);
        resolve(removed);
      };
      transaction.onerror = () => reject(transaction.error || new Error(t('history.store.delete_failed')));
    });
  };

  // Loescht genau die genannten Schluessel. Der Verdichtungslauf weiss nach
  // dem Lesen exakt, welche Saetze er verbraucht hat - ein Bereichsloeschen
  // ueber alle Serien muesste stattdessen den gesamten Store durchlaufen.
  const deleteKeys = async (tier, keys) => {
    if (!keys.length) return 0;
    const database = await open();
    const name = storeNameFor(tier);
    const bytesPerRow = tier === 'raw' ? ROW_BYTES_RAW : ROW_BYTES_ROLLUP;
    return new Promise((resolve, reject) => {
      const transaction = database.transaction([name, META_STORE], 'readwrite');
      const target = transaction.objectStore(name);
      const metaStore = transaction.objectStore(META_STORE);
      let removed = 0;
      let settled = 0;
      keys.forEach(key => {
        const existing = target.getKey(key);
        existing.onsuccess = () => {
          if (existing.result !== undefined) {
            target.delete(key);
            removed += 1;
          }
          settled += 1;
          if (settled === keys.length) {
            const current = metaStore.get('bytes');
            current.onsuccess = () => {
              const value = Math.max(0, (current.result ? Number(current.result.value) : 0) - removed * bytesPerRow);
              metaStore.put({key: 'bytes', value});
            };
          }
        };
      });
      transaction.oncomplete = () => {
        invalidateRows(tier, keys.map(key => ({series: key[0], ts: key[1]})));
        resolve(removed);
      };
      transaction.onerror = () => reject(transaction.error || new Error(t('history.store.delete_failed')));
    });
  };

  // Alle Serien eines Stores. Der Cursor springt nach jedem Treffer auf
  // [series, Infinity], also direkt an den Anfang der naechsten Serie - ein
  // Schritt je Serie statt je Satz. Infinity statt 0xffff aus demselben
  // Grund wie in readAllFiltered(): Praefix-Namen wie entity:shelly1 und
  // entity:shelly11 duerfen sich nicht gegenseitig ueberspringen.
  const seriesOf = (database, name) => new Promise((resolve, reject) => {
    const names = [];
    const request = database.transaction(name, 'readonly').objectStore(name).openKeyCursor();
    request.onsuccess = () => {
      const cursor = request.result;
      if (!cursor) {
        resolve(names);
        return;
      }
      const series = cursor.key[0];
      names.push(series);
      cursor.continue([series, Infinity]);
    };
    request.onerror = () => reject(request.error || new Error(t('history.store.coverage_failed')));
  });

  // Zaehlt [from, to) je Zelle in EINER Lesetransaktion. count() laeuft im
  // Browser nativ und reicht keinen einzelnen Schluessel nach JavaScript
  // durch.
  const countBuckets = (database, name, cells) => new Promise((resolve, reject) => {
    const counts = new Array(cells.length).fill(0);
    if (!cells.length) {
      resolve(counts);
      return;
    }
    const transaction = database.transaction(name, 'readonly');
    const target = transaction.objectStore(name);
    cells.forEach((cell, index) => {
      const request = target.count(window.IDBKeyRange.bound([cell.series, cell.from], [cell.series, cell.to], false, true));
      request.onsuccess = () => { counts[index] = request.result; };
    });
    transaction.oncomplete = () => resolve(counts);
    transaction.onerror = () => reject(transaction.error || new Error(t('history.store.coverage_failed')));
    transaction.onabort = () => reject(transaction.error || new Error(t('history.store.coverage_failed')));
  });

  // Deckungsraster einer Stufe: je Serie die Anzahl vorhandener Saetze pro
  // Rasterbucket. Frueher lief hier ein Schluessel-Cursor ueber den ganzen
  // Store - bei sieben Tagen Minutenwerten rund hunderttausend Schritte, und
  // das nach jedem Verdichtungslauf. Jetzt zaehlt count() je Serie und
  // Bucket.
  const coverage = async (tier, fromTs, toTs, stepMs) => {
    const database = await open();
    const name = storeNameFor(tier);
    const buckets = Math.max(0, Math.ceil((toTs - fromTs) / stepMs));
    const cacheable = fromTs % stepMs === 0;
    const generation = generations[tier] || 0;
    if (cacheable) pruneBefore(tier, stepMs, fromTs);
    const names = await seriesOf(database, name);
    const cells = [];
    const perSeries = {};
    names.forEach(series => {
      perSeries[series] = new Array(buckets).fill(0);
      for (let index = 0; index < buckets; index += 1) {
        const from = fromTs + index * stepMs;
        const to = Math.min(from + stepMs, toTs);
        // Nur ein Bucket, der vor toTs endet, ist abgeschlossen. Der Bucket
        // mit "jetzt" waechst noch und wird jedes Mal gezaehlt.
        const key = cacheable && to === from + stepMs ? cacheKey(tier, stepMs, series, from) : null;
        const hit = key === null ? undefined : coverageCache.get(key);
        if (hit) perSeries[series][index] = hit.n;
        else cells.push({series, index, from, to, key});
      }
    });
    const counts = await countBuckets(database, name, cells);
    const fresh = (generations[tier] || 0) === generation;
    cells.forEach((cell, position) => {
      perSeries[cell.series][cell.index] = counts[position];
      if (fresh && cell.key !== null) {
        if (!cachedSteps[tier]) cachedSteps[tier] = new Set();
        cachedSteps[tier].add(stepMs);
        coverageCache.set(cell.key, {tier, stepMs, series: cell.series, bucketFrom: cell.from, n: counts[position]});
      }
    });
    const result = {};
    names.forEach(series => {
      const n = perSeries[series];
      if (n.some(value => value > 0)) result[String(series)] = {from: fromTs, step: stepMs, n};
    });
    return result;
  };

  // Schreibt NUR Saetze, deren Schluessel noch fehlt. Der Unterschied zu
  // write() ist die eine Zeile, auf der der ganze Austausch ruht: fremde
  // Daten duerfen das eigene Messgut nicht ersetzen. Dadurch ist ein
  // zweites Empfangen derselben Lieferung folgenlos.
  const writeMissing = async (tier, rows) => {
    if (!rows.length) return 0;
    const database = await open();
    const name = storeNameFor(tier);
    const bytesPerRow = tier === 'raw' ? ROW_BYTES_RAW : ROW_BYTES_ROLLUP;
    return new Promise((resolve, reject) => {
      const transaction = database.transaction([name, META_STORE], 'readwrite');
      const target = transaction.objectStore(name);
      const metaStore = transaction.objectStore(META_STORE);
      let added = 0;
      let settled = 0;
      rows.forEach(row => {
        const existing = target.getKey([row.series, row.ts]);
        existing.onsuccess = () => {
          if (existing.result === undefined) {
            target.put(row);
            added += 1;
          }
          settled += 1;
          if (settled === rows.length) {
            const current = metaStore.get('bytes');
            current.onsuccess = () => {
              const value = (current.result ? Number(current.result.value) : 0) + added * bytesPerRow;
              metaStore.put({key: 'bytes', value});
            };
          }
        };
      });
      transaction.oncomplete = () => {
        invalidateRows(tier, rows);
        resolve(added);
      };
      transaction.onerror = () => reject(transaction.error || new Error(t('history.store.merge_failed')));
      transaction.onabort = () => reject(transaction.error || new Error(t('history.store.merge_failed')));
    });
  };

  const seriesNames = async () => {
    const database = await open();
    const names = [];
    const seen = new Set();
    for (const tier of Object.keys(TIERS)) {
      // eslint-disable-next-line no-await-in-loop
      await new Promise((resolve, reject) => {
        const request = database.transaction(storeNameFor(tier), 'readonly').objectStore(storeNameFor(tier)).openCursor();
        request.onsuccess = () => {
          const cursor = request.result;
          if (!cursor) {
            resolve();
            return;
          }
          const series = String(cursor.value.series);
          if (!seen.has(series)) {
            seen.add(series);
            names.push(series);
          }
          cursor.continue();
        };
        request.onerror = () => reject(request.error || new Error(t('history.store.series_read_failed')));
      });
    }
    return names;
  };

  const bounds = async () => {
    const database = await open();
    let oldest = null;
    let newest = null;
    for (const tier of Object.keys(TIERS)) {
      // eslint-disable-next-line no-await-in-loop
      await new Promise((resolve, reject) => {
        const request = database.transaction(storeNameFor(tier), 'readonly').objectStore(storeNameFor(tier)).openCursor();
        request.onsuccess = () => {
          const cursor = request.result;
          if (!cursor) {
            resolve();
            return;
          }
          const ts = Number(cursor.value.ts);
          if (oldest === null || ts < oldest) oldest = ts;
          if (newest === null || ts > newest) newest = ts;
          cursor.continue();
        };
        request.onerror = () => reject(request.error || new Error(t('history.store.bounds_read_failed')));
      });
    }
    return {oldest, newest};
  };

  const estimate = async () => {
    if (!navigator.storage || !navigator.storage.estimate) return null;
    try {
      const value = await navigator.storage.estimate();
      return {usage: Number(value.usage) || 0, quota: Number(value.quota) || 0};
    } catch (error) {
      return null;
    }
  };

  // Bittet den Browser, diese Datenbank nicht bei Speicherdruck zu
  // verwerfen. Ohne diese Bitte ist die Historie "best effort" und kann
  // ersatzlos verschwinden - auf iOS bereits nach wenigen Wochen ohne
  // Seitenaufruf. Rueckgabe null heisst: der Browser kennt die API nicht.
  const persist = async () => {
    if (!navigator.storage || !navigator.storage.persist) return null;
    try {
      if (navigator.storage.persisted && await navigator.storage.persisted()) return true;
      return await navigator.storage.persist();
    } catch (error) {
      return null;
    }
  };

  window.HistoryStore = {
    ROW_BYTES_RAW, ROW_BYTES_ROLLUP, TIERS,
    open, writeRaw, writeRollup, readRange, extent, deleteRange, deleteKeys, seriesNames, bounds,
    meta, setMeta, bytesUsed, estimate, persist, coverage, coverageCacheSize, writeMissing,
  };
})();
