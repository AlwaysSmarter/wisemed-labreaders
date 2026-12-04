// Native EZPL capabilities from EZPL_EN_J_20180226. Shared by both settings pages.
(function (root) {
  const types = ["B0", "B2", "B3", "B7", "B8", "B9", "BA", "BC", "BD", "BE", "BF", "BK", "BM", "BO", "BP", "BQ", "BR", "BU", "BX", "BZ"];
  const linear = ["B2", "B3", "B8", "B9", "BA", "BC", "BE", "BK", "BM", "BP", "BU", "BZ"];
  const options = {
    e: ["B2", "B3", "BM"], f: [...linear, "BR"],
    b: ["B0", "BO"], d: ["B0", "BO"], m: ["B0", "BO"], c: ["B0", "BO"],
    ec: ["BQ"], syn: ["BD"], n: ["BD"], sl: ["B7"], ce: ["B7"], re: ["B7"],
    cdm: ["BC"], upsm: ["BD"], qm: ["BQ"], nmod: ["BF"], ssc: ["BK"], stc: ["BK"],
    mv: ["BQ"], sw: ["BR"], sym: ["BR"], dma: ["BX"], ccode: ["BD"], zip: ["BD"], service: ["BD"],
    o: types, w: types.filter(t => t !== "BD"), h: [...linear, "B7", "BF", "BR"],
  };
  const defaults = { e: "N", f: "N", g: "N", gwc: "N", tr: "N", c: "N", b: "2", n: "1", syn: "1", s: "0", dmq: "200", dmf: "6", dme: "", pct: "0", sh: "1", ce: "0", re: "0" };
  function rule(key, type) {
    if (key === "othercfg_printer_resolution") return { values: ["200", "203"], fallback: "203", note: "DT2: 203 dpi (200 este alias compatibil)." };
    if (key === "othercfg_printer_barcode") return { values: types, fallback: "B3" };
    if (key === "othercfg_print_tubecode_boxc") return { values: ["B"], fallback: "B" };
    if (key === "othercfg_print_tubecode_boxr") return { disabled: true, fallback: "0" };
    if (key === "othercfg_bc_widenarowr") return { disabled: !linear.includes(type) && type !== "BR" };
    const prefix = "othercfg_print_bcodeopt_";
    if (!key.startsWith(prefix)) return {};
    const opt = key.slice(prefix.length);
    if (!options[opt]?.includes(type)) return { disabled: true, fallback: defaults[opt] };
    if (opt === "upsm") return { values: ["2", "3", "4", "6"], fallback: "4" };
    return {};
  }
  function apply(control, key, type, enabled) {
    const capability = enabled ? rule(key, type) : {};
    control.disabled = !!capability.disabled;
    control.title = capability.disabled ? "Indisponibil în protocolul nativ GODEX EZPL" : (capability.note || "");
    if (control.options) {
      Array.from(control.options).forEach(option => { option.disabled = !!capability.values && !capability.values.includes(option.value); });
    }
    if (enabled && capability.values && !capability.values.includes(control.value)) control.value = capability.fallback;
    if (enabled && capability.disabled && capability.fallback !== undefined) control.value = capability.fallback;
  }
  root.GodexCapabilities = { types, linear, rule, apply };
  if (typeof module !== "undefined") module.exports = root.GodexCapabilities;
})(typeof globalThis !== "undefined" ? globalThis : this);
