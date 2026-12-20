var doc = __undakit_event__.doc;
if (doc.status === "locked" && __undakit_event__.action === "edit") {
  throw new Error("Locked payroll periods require an approved adjustment.");
}
