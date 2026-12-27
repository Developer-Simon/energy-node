// until: wartet, bis check() etwas Wahres liefert, statt eine feste Zeit zu
// schlafen. Ein fester Timer verliert unter Last gegen Alpine: x-show legt das
// Ausblenden erst nach dem Flush in ein eigenes setTimeout, und dauert der
// Flush laenger als die feste Zeit, ist der Timer des Tests zuerst dran.
//
// Geprueft wird erst nach einem Durchlauf der Ereignisschleife. Alpines Flush
// (Microtasks) ist dann durch, und eine Bedingung, die schon vor der Aenderung
// galt, wird nicht am alten Stand gemessen.
export async function until(check, message, timeout = 10000) {
  const deadline = Date.now() + timeout;
  let cause;
  for (;;) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    // Vor der Pruefung gelesen: nach einem langen Haenger zaehlt sie noch.
    const expired = Date.now() >= deadline;
    cause = undefined;
    try {
      if (check()) {
        return;
      }
    } catch (error) {
      cause = error; // z. B. ein Element, das noch fehlt
    }
    if (expired) {
      throw new Error(`nicht eingetreten: ${message}`, { cause });
    }
  }
}
