/** Public release schema. Explicit fields prevent accidental publication of internal records. */
export function validateRelease(value) {
  const exact = (object, keys) => {
    if (
      !object ||
      typeof object !== "object" ||
      Array.isArray(object) ||
      Object.keys(object).some((key) => !keys.includes(key)) ||
      keys.some((key) => !(key in object))
    )
      throw new Error("Unexpected or missing public fields");
  };
  const identifier = (value) =>
    typeof value === "string" &&
    /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$/.test(value);
  const label = (value) =>
    typeof value === "string" && value.trim().length > 0 && value.length <= 160;
  exact(value, [
    "schemaVersion",
    "benchmarkVersion",
    "releaseId",
    "publishedAt",
    "records",
  ]);
  if (
    value.schemaVersion !== 1 ||
    !identifier(value.benchmarkVersion) ||
    !identifier(value.releaseId) ||
    typeof value.publishedAt !== "string" ||
    !Number.isFinite(Date.parse(value.publishedAt)) ||
    !Array.isArray(value.records)
  )
    throw new Error("Invalid release metadata");
  const ids = new Set();
  for (const record of value.records) {
    exact(record, [
      "id",
      "agent",
      "model",
      "completionRate",
      "score",
      "durationSeconds",
      "tokens",
      "costUSD",
    ]);
    if (
      !identifier(record.id) ||
      ids.has(record.id) ||
      !label(record.agent) ||
      !label(record.model)
    )
      throw new Error("Invalid or duplicate result identity");
    ids.add(record.id);
    for (const key of [
      "completionRate",
      "score",
      "durationSeconds",
      "tokens",
      "costUSD",
    ])
      if (!Number.isFinite(record[key]) || record[key] < 0)
        throw new Error("Invalid metric");
    if (record.completionRate > 1 || !Number.isSafeInteger(record.tokens))
      throw new Error("Invalid metric range");
  }
  return value;
}
