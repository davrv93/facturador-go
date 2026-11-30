"use strict";
/* Visor de facturador-go: emite, muestra el estado en vivo (SSE) y abre cada comprobante por dentro. */
const $ = (s, r = document) => r.querySelector(s);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const soles = (n) => "S/ " + Number(n || 0).toFixed(2);
const hora = (f) => (f ? new Date(f).toLocaleTimeString("es-PE", { hour: "2-digit", minute: "2-digit", second: "2-digit" }) : "");
const r2 = (x) => Math.round(x * 100 + Math.sign(x) * 1e-9) / 100;
const NOMBRES = { "01": "Factura", "03": "Boleta", "07": "Nota de crédito" };
const ESTADOS = { registrado: "registrado", firmado: "firmado", enviando: "enviando", pendiente_envio: "reintentando",
  aceptado: "aceptado", observado: "observado", rechazado: "rechazado", error: "error", anulado: "anulado" };
const PRODUCTOS = [
  ["ARZ-5K", "Arroz Costeño extra 5 kg", 24.9], ["LCH-400", "Leche Gloria azul 400 g", 4.2], ["ACT-1L", "Aceite Primor 1 L", 11.5],
  ["AZU-1K", "Azúcar rubia 1 kg", 4.3], ["PAN-UN", "Pan francés", 0.3], ["HUE-KG", "Huevos rosados 1 kg", 9.8],
];

let token = "";
let empresa = null;
let docs = new Map();
let filtro = "";
let abierto = null;
let pestana = "recorrido";

async function api(ruta, op = {}) {
  const h = Object.assign({ Authorization: "Bearer " + token }, op.headers || {});
  if (op.json !== undefined) { h["Content-Type"] = "application/json"; op.body = JSON.stringify(op.json); }
  const r = await fetch(ruta, Object.assign({}, op, { headers: h }));
  const tipo = r.headers.get("Content-Type") || "";
  const datos = tipo.includes("json") ? await r.json() : await r.text();
  if (!r.ok) {
    const e = new Error((datos && datos.error) || "HTTP " + r.status);
    e.detalles = datos && datos.detalles; e.status = r.status;
    throw e;
  }
  return datos;
}

function mensaje(el, txt, clase = "") { el.className = "msg " + clase; el.textContent = txt; }

// ---------- arranque ----------
async function iniciar() {
  try { token = localStorage.getItem("fgo_token") || ""; } catch (e) { token = ""; }
  if (!token) {
    try { token = (await (await fetch("api/demo")).json()).token || ""; } catch (e) { token = ""; }
  }
  if (!token) return pedirToken();
  try { empresa = await api("api/empresa"); } catch (e) {
    try { localStorage.removeItem("fgo_token"); } catch (x) { /* nada */ }
    return pedirToken(e.message);
  }
  try { localStorage.setItem("fgo_token", token); } catch (e) { /* sin almacenamiento */ }
  pintarEmpresa();
  pintarProductos();
  agregarItem(PRODUCTOS[0], 2); agregarItem(PRODUCTOS[1], 6);
  await Promise.all([cargarDocs(), cargarWebhooks(), cargarRecibidos()]);
  conectar();
  setInterval(cargarRecibidos, 3000);
}

function pedirToken(err) {
  $("#emp").innerHTML = `<form id="fTok" class="enlinea"><input name="t" placeholder="token de la empresa (fgo_…)" aria-label="Token">
    <button>Entrar</button></form>${err ? `<small>${esc(err)}</small>` : ""}`;
  $("#fTok").addEventListener("submit", (ev) => { ev.preventDefault(); token = ev.target.t.value.trim(); iniciar(); });
}

function pintarEmpresa() {
  $("#emp").innerHTML = `${esc(empresa.nombre_comercial || empresa.razon_social)}<small>RUC ${esc(empresa.ruc)}</small>`;
  const amb = $("#amb");
  amb.textContent = empresa.ambiente === "beta" ? "SUNAT BETA · pruebas" : "SUNAT PRODUCCIÓN";
  amb.className = "pildora" + (empresa.ambiente === "beta" ? " beta" : "");
  const c = empresa.certificado;
  const pc = $("#cert");
  if (c) {
    pc.textContent = (c.de_prueba ? "cert. de prueba" : "certificado") + " · " + c.dias_restantes + " días";
    pc.className = "pildora" + (c.vigente ? " ok" : "");
    $("#certInfo").innerHTML = `<dl class="kv">
      <dt>Sujeto</dt><dd>${esc(c.sujeto)}</dd><dt>Emisor</dt><dd>${esc(c.emisor)}</dd>
      <dt>Vigencia</dt><dd>${new Date(c.desde).toLocaleDateString("es-PE")} → ${new Date(c.hasta).toLocaleDateString("es-PE")}</dd>
      <dt>Llave</dt><dd>RSA ${c.bits_llave} bits${c.autofirmado ? " · autofirmado" : ""}</dd>
      <dt>Huella</dt><dd><code>${esc(c.huella_sha256.slice(0, 32))}…</code></dd></dl>`;
  } else {
    pc.textContent = "sin certificado"; pc.className = "pildora";
    $("#certInfo").innerHTML = `<p class="nota">Sin certificado no se puede firmar. Sube el .pfx de la empresa o, en beta, usa el de prueba.</p>`;
  }
}

// ---------- emitir ----------
function pintarProductos() {
  $("#productos").innerHTML = PRODUCTOS.map((p, i) => `<button type="button" data-i="${i}">+ ${esc(p[1].split(" ").slice(0, 2).join(" "))}</button>`).join("");
  $("#productos").addEventListener("click", (ev) => { const b = ev.target.closest("button"); if (b) agregarItem(PRODUCTOS[+b.dataset.i], 1); });
}

function agregarItem(p, cant) {
  const tr = document.createElement("tr");
  tr.dataset.codigo = p[0];
  tr.innerHTML = `<td><input name="d" value="${esc(p[1])}" aria-label="Producto"></td><td><input name="c" type="number" min="0.001" step="any" value="${cant}" aria-label="Cantidad"></td>
    <td><input name="p" type="number" min="0.01" step="0.01" value="${p[2].toFixed(2)}" aria-label="Precio con IGV"></td><td><button type="button" class="x" aria-label="Quitar">×</button></td>`;
  $("#items").appendChild(tr);
  calcular();
}

function leerItems() {
  return [...$("#items").rows].map((tr) => ({ codigo: tr.dataset.codigo || "", descripcion: tr.querySelector("[name=d]").value.trim(),
    cantidad: parseFloat(tr.querySelector("[name=c]").value) || 0, precio: parseFloat(tr.querySelector("[name=p]").value) || 0 }));
}

// Mismo cálculo que el servidor: el precio incluye IGV; la base es total / 1.18.
function calcular() {
  let base = 0, igv = 0;
  for (const it of leerItems()) { const t = r2(it.cantidad * it.precio), b = r2(t / 1.18); base += b; igv += r2(t - b); }
  base = r2(base); igv = r2(igv);
  $("#totales").innerHTML = `<span>Op. gravada</span><span class="r">${soles(base)}</span><span>IGV 18 %</span><span class="r">${soles(igv)}</span>
    <b>Total</b><b class="r">${soles(base + igv)}</b>`;
}

$("#items").addEventListener("input", calcular);
$("#items").addEventListener("click", (ev) => { if (ev.target.closest(".x")) { ev.target.closest("tr").remove(); calcular(); } });
document.querySelectorAll("[name=tipo]").forEach((r) => r.addEventListener("change", () => {
  const f = $("#fEmitir");
  f.classList.toggle("modo-nc", f.tipo.value === "07");
  $("#bEmitir").disabled = false;
  $("#bEmitir").textContent = f.tipo.value === "07" ? "Preparar la nota de crédito" : "Firmar y enviar";
  if (f.tipo.value === "07") return pintarElegirNC();
  if (f.tipo.value === "01") { f.tdoc.value = "6"; f.ndoc.value = "20123456789"; f.cliente.value = "EMPRESA DE PRUEBA S.A.C."; }
  else { f.tdoc.value = "1"; f.ndoc.value = "12345678"; f.cliente.value = "ROSA QUISPE"; }
}));

// Una nota de crédito siempre corrige un comprobante que SUNAT ya aceptó: primero se elige cuál.
const corregible = (d) => ["01", "03"].includes(d.tipo) && ["aceptado", "observado"].includes(d.estado);
function pintarElegirNC() {
  const xs = [...docs.values()].filter(corregible).sort((a, b) => String(b.creado || "").localeCompare(String(a.creado || "")));
  const previo = $("#ncDoc") && $("#ncDoc").value;
  $("#ncElegir").innerHTML = xs.length
    ? `<label>¿Qué comprobante corriges?<select id="ncDoc">${xs.map((d) => `<option value="${esc(d.id)}"${d.id === previo ? " selected" : ""}>${esc(d.numero)} · ${esc(d.cliente)} · ${soles(d.total)}</option>`).join("")}</select></label>
       <p class="nota">La nota de crédito no borra nada: es otro comprobante que resta. Se puede devolver, descontar o anular.</p>`
    : `<p class="nota">Todavía no hay boletas ni facturas aceptadas. Emite una primero: solo se corrige lo que SUNAT ya aceptó.</p>`;
  $("#bEmitir").disabled = !xs.length;
}

$("#fEmitir").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const f = ev.target, m = $("#mEmitir"), b = $("#bEmitir");
  const tipo = f.tipo.value;
  if (tipo === "07") { if ($("#ncDoc")) abrir($("#ncDoc").value, false, "nc"); return; }
  const cuerpo = { tipo, serie: tipo === "01" ? "FGO1" : "BGO1",
    cliente: { tipo_doc: f.tdoc.value, num_doc: f.tdoc.value === "0" ? "" : f.ndoc.value.trim(), razon_social: f.cliente.value.trim() },
    items: leerItems() };
  b.disabled = true; mensaje(m, f.enviar.checked ? "Firmando y enviando a SUNAT…" : "Firmando…");
  try {
    const d = await api("api/comprobantes?enviar=" + f.enviar.checked, { method: "POST", json: cuerpo });
    upsert(d);
    const bien = ["aceptado", "observado", "firmado"].includes(d.estado);
    mensaje(m, `${d.numero}: ${ESTADOS[d.estado] || d.estado}${d.cdr ? " · " + d.cdr.descripcion : ""}${d.error ? " · " + d.error.mensaje : ""}`, bien ? "ok" : "err");
  } catch (e) {
    mensaje(m, e.message + (e.detalles ? ": " + e.detalles.join("; ") : ""), "err");
  } finally { b.disabled = false; }
});

// ---------- lista ----------
async function cargarDocs() {
  const lista = await api("api/documentos");
  docs = new Map(lista.map((d) => [d.id, d]));
  pintarDocs();
}

function upsert(d, nuevo) {
  const previo = docs.get(d.id) || {};
  docs.set(d.id, Object.assign({}, previo, d));
  pintarDocs(nuevo ? d.id : null);
  if ($("#fEmitir").classList.contains("modo-nc")) pintarElegirNC();
  if (abierto === d.id && pestana !== "nc") abrir(d.id, true);
}

function pasaFiltro(d) {
  if (!filtro) return true;
  return d.tipo === filtro;
}

function pintarDocs(resaltar) {
  const filas = [...docs.values()].filter(pasaFiltro).sort((a, b) => String(b.creado || "").localeCompare(String(a.creado || "")));
  $("#docs").innerHTML = filas.length ? filas.map((d) => `<tr data-id="${esc(d.id)}" class="${d.id === resaltar ? "nuevo" : ""}">
      <td><span class="n">${esc(d.numero)}</span><br><small>${esc(NOMBRES[d.tipo] || d.tipo)}</small></td>
      <td>${esc(d.cliente)}</td><td class="num">${soles(d.total)}</td>
      <td><span class="estado e-${esc(d.estado)}">${esc(ESTADOS[d.estado] || d.estado)}</span></td><td>${hora(d.actualizado)}</td></tr>`).join("")
    : `<tr><td colspan="5" class="vacio">Aún no hay comprobantes. Emite una boleta a la izquierda.</td></tr>`;
}

$("#docs").addEventListener("click", (ev) => { const tr = ev.target.closest("tr[data-id]"); if (tr) abrir(tr.dataset.id); });
$("#filtros").addEventListener("click", (ev) => {
  const b = ev.target.closest("button"); if (!b) return;
  filtro = b.dataset.f;
  $("#filtros").querySelectorAll("button").forEach((x) => x.setAttribute("aria-pressed", String(x === b)));
  pintarDocs();
});

// ---------- emisor de status (SSE) ----------
function conectar() {
  const es = new EventSource("api/eventos?token=" + encodeURIComponent(token));
  es.addEventListener("open", () => $("#vivo").classList.add("on"));
  es.addEventListener("error", () => $("#vivo").classList.remove("on"));
  es.onmessage = null;
  ["comprobante.registrado", "comprobante.firmado", "comprobante.enviado", "comprobante.aceptado", "comprobante.observado",
    "comprobante.rechazado", "comprobante.error", "comprobante.pendiente", "comprobante.anulado"].forEach((t) =>
    es.addEventListener(t, (m) => { const ev = JSON.parse(m.data); upsert(ev.datos, t === "comprobante.registrado"); registrar(ev); }));
}

function registrar(ev, clase) {
  const d = ev.datos || {};
  const c = clase || (/aceptado|anulado/.test(ev.tipo) ? "ok" : /rechazado|error/.test(ev.tipo) ? "mal" : /pendiente/.test(ev.tipo) ? "med" : "");
  const li = document.createElement("li");
  li.className = c;
  li.innerHTML = `<b>${esc(ev.tipo)}</b> · ${esc(d.numero || "")} <small>${hora(ev.fecha || Date.now())}</small><br><small>${esc(d.ultimo_paso || "")}</small>`;
  const ol = $("#eventos"); ol.prepend(li);
  while (ol.children.length > 60) ol.lastChild.remove();
}

async function cargarRecibidos() {
  try {
    const xs = await api("api/demo/recibidos");
    $("#recibidos").innerHTML = xs.length ? xs.map((x) => `<li class="${x.firma_valida ? "ok" : "mal"}"><b>${esc(x.evento)}</b> · ${esc((x.datos && x.datos.numero) || "")}
      <small>${hora(x.recibido)}</small><br><small>${x.firma_valida ? "firma HMAC válida ✓" : "firma inválida: descartado"} · ${esc((x.datos && x.datos.estado) || "")}</small></li>`).join("")
      : `<li><small>Cuando cambie un estado, la tienda recibirá aquí el aviso firmado.</small></li>`;
  } catch (e) { /* sin demo */ }
}

// ---------- certificado ----------
$("#fCert").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const m = $("#mCert"), fd = new FormData(ev.target);
  if (!fd.get("archivo") || !fd.get("archivo").size) return mensaje(m, "Elige el archivo del certificado.", "err");
  try {
    await api("api/certificado", { method: "POST", body: fd });
    empresa = await api("api/empresa"); pintarEmpresa(); ev.target.reset();
    mensaje(m, "Certificado aceptado y guardado cifrado.", "ok");
  } catch (e) { mensaje(m, e.message, "err"); }
});
$("#bCertPrueba").addEventListener("click", async () => {
  const m = $("#mCert");
  try { await api("api/certificado/prueba", { method: "POST" }); empresa = await api("api/empresa"); pintarEmpresa(); mensaje(m, "Listo: certificado de prueba de SUNAT beta.", "ok"); }
  catch (e) { mensaje(m, e.message, "err"); }
});

// ---------- webhooks ----------
async function cargarWebhooks() {
  const ws = await api("api/webhooks");
  $("#whs").innerHTML = ws.length ? ws.map((w) => `<li><code>${esc(w.url)}</code><button data-p="${esc(w.id)}" title="Enviar un evento de prueba">Probar</button>
    <button data-b="${esc(w.id)}" aria-label="Borrar">×</button></li>`).join("") : `<li><small>Sin webhooks: la tienda no se entera de nada.</small></li>`;
}
$("#whs").addEventListener("click", async (ev) => {
  const p = ev.target.closest("[data-p]"), b = ev.target.closest("[data-b]"), m = $("#mWh");
  try {
    if (p) { const r = await api(`api/webhooks/${p.dataset.p}/probar`, { method: "POST" }); mensaje(m, r.error ? `Falló: ${r.error}` : `HTTP ${r.status} en ${r.ms} ms`, r.error ? "err" : "ok"); }
    if (b) { await api(`api/webhooks/${b.dataset.b}`, { method: "DELETE" }); await cargarWebhooks(); }
  } catch (e) { mensaje(m, e.message, "err"); }
});
$("#fWh").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  try { const r = await api("api/webhooks", { method: "POST", json: { url: ev.target.url.value.trim(), eventos: ["*"] } });
    mensaje($("#mWh"), "Secreto (guárdalo, no se vuelve a mostrar): " + r.secreto, "ok"); ev.target.reset(); cargarWebhooks(); }
  catch (e) { mensaje($("#mWh"), e.message, "err"); }
});

// ---------- detalle ----------
const dlg = $("#det");
$("#detCerrar").addEventListener("click", () => dlg.close());
dlg.addEventListener("close", () => { abierto = null; });
$("#tabs").addEventListener("click", (ev) => { const b = ev.target.closest("button"); if (b) { pestana = b.dataset.t; abrir(abierto, true); } });

async function abrir(id, refresco, tab) {
  abierto = id;
  if (tab) pestana = tab; else if (!refresco) pestana = "recorrido";
  if (!dlg.open) dlg.showModal();
  let d;
  try { d = await api("api/documentos/" + id); } catch (e) { $("#detCuerpo").textContent = e.message; return; }
  $("#tabNC").hidden = !corregible(d);
  if (pestana === "nc" && !corregible(d)) pestana = "recorrido";
  $("#tabs").querySelectorAll("button").forEach((b) => b.setAttribute("aria-selected", String(b.dataset.t === pestana)));
  $("#detTitulo").textContent = `${NOMBRES[d.tipo] || d.tipo} ${d.numero}`;
  $("#detSub").innerHTML = `${esc(d.cliente)} · ${soles(d.total)} · <span class="estado e-${esc(d.estado)}">${esc(ESTADOS[d.estado] || d.estado)}</span>`;
  const cuerpo = $("#detCuerpo");
  if (pestana === "recorrido") cuerpo.innerHTML = vistaRecorrido(d);
  if (pestana === "xml") cuerpo.innerHTML = `<p class="nota">El XML UBL 2.1 tal como se envió. La firma digital (resaltada) va dentro de <code>ext:ExtensionContent</code>. Hash: <code data-lupa="hash">${esc(d.hash)}</code>
    <br>Enciende la <b>🔍 lupa</b> (tecla L) y pasa el mouse por cualquier etiqueta: te dice qué es y qué significa su valor.</p><pre class="xml">${await xmlBonito(`api/documentos/${id}/xml`)}</pre>`;
  if (pestana === "cdr") cuerpo.innerHTML = d.cdr ? `${resumenCDR(d)}<pre class="xml">${await xmlBonito(`api/documentos/${id}/cdr`)}</pre>` : `<p class="nota">Todavía no hay CDR: envía el comprobante a SUNAT.</p>`;
  if (pestana === "pdf") cuerpo.innerHTML = `<div class="acciones" style="margin-bottom:.6rem"><button data-fmt="a4">A4</button><button data-fmt="ticket">Ticket 80 mm</button></div><iframe title="Representación impresa" src="api/documentos/${esc(id)}/pdf?token=${encodeURIComponent(token)}"></iframe>`;
  if (pestana === "soap") cuerpo.innerHTML = vistaSOAP(d);
  if (pestana === "nc") { cuerpo.innerHTML = vistaNC(d); ncPrevia(); }
  pintarAcciones(d);
}

$("#detCuerpo").addEventListener("click", (ev) => {
  const b = ev.target.closest("[data-fmt]");
  if (b) $("#detCuerpo iframe").src = `api/documentos/${abierto}/pdf?formato=${b.dataset.fmt}&token=${encodeURIComponent(token)}`;
});

function resumenCDR(d) {
  return `<dl class="resumen-cdr"><dt>Código</dt><dd class="codigo">${esc(d.cdr.codigo)}</dd><dt>Descripción</dt><dd>${esc(d.cdr.descripcion)}</dd>
    ${(d.cdr.notas || []).length ? `<dt>Observaciones</dt><dd>${d.cdr.notas.map(esc).join("<br>")}</dd>` : ""}</dl>`;
}

function vistaRecorrido(d) {
  const pasos = (d.historial || []).map((p) => `<li class="e-${esc(p.estado)}" style="background:none"><time>${hora(p.fecha)}</time>
    <span class="estado e-${esc(p.estado)}">${esc(ESTADOS[p.estado] || p.estado)}</span><p>${esc(p.detalle || "")}</p></li>`).join("");
  return `${d.cdr ? resumenCDR(d) : ""}${d.error ? `<p class="msg err">${esc(d.error.codigo)}: ${esc(d.error.mensaje)}</p>` : ""}
<ol class="recorrido">${pasos}</ol>`;
}

function vistaSOAP(d) {
  const xs = d.intercambios || [];
  if (!xs.length) return `<p class="nota">Aún no se habló con SUNAT.</p>`;
  return `<div class="soap">${xs.map((x) => `<h3>${esc(x.operacion)} → HTTP ${x.http_status} en ${Math.round(x.duracion_ns / 1e6)} ms</h3>
    <p class="nota">${esc(x.endpoint)} · la clave SOL nunca se guarda ni se muestra</p>
    <pre class="xml">${bonito(x.solicitud)}</pre><pre class="xml" style="margin-top:.5rem">${bonito(x.respuesta)}</pre>`).join("")}</div>`;
}

function pintarAcciones(d) {
  const a = [];
  if (d.clase === "comprobante" && ["firmado", "pendiente_envio", "error"].includes(d.estado)) a.push(`<button data-a="enviar">Enviar a SUNAT</button>`);
  if (corregible(d) && pestana !== "nc") a.push(`<button data-a="nc">Emitir nota de crédito…</button>`);
  a.push(`<a href="api/documentos/${esc(d.id)}/xml?descargar=1&token=${encodeURIComponent(token)}"><button>Descargar XML</button></a>`);
  if (d.cdr) a.push(`<a href="api/documentos/${esc(d.id)}/cdr.zip?descargar=1&token=${encodeURIComponent(token)}"><button>Descargar CDR</button></a>`);
  $("#detAcciones").innerHTML = a.join("") + `<p class="msg" id="mDet" role="status"></p>`;
}

$("#detAcciones").addEventListener("click", async (ev) => {
  const b = ev.target.closest("[data-a]"); if (!b) return;
  const m = $("#mDet"), id = abierto;
  if (b.dataset.a === "nc") return abrir(id, true, "nc");
  b.disabled = true;
  try {
    const d = await api("api/documentos/" + id);
    if (b.dataset.a === "enviar") upsert(await api(`api/documentos/${id}/enviar`, { method: "POST" }));
  } catch (e) { mensaje(m, e.message + (e.detalles ? ": " + e.detalles.join("; ") : ""), "err"); }
  finally { b.disabled = false; }
});

// ---------- asistente de nota de crédito ----------
// Catálogo 09 de SUNAT, con los motivos que este laboratorio arma (todos probados contra SUNAT beta).
const MOTIVOS = [
  { c: "01", n: "Anulación de la operación", d: "La venta no debió existir. Resta todo y el comprobante queda anulado.", modo: "total" },
  { c: "02", n: "Anulación por error en el RUC", d: "Pusiste mal el RUC del cliente. Anulas esta factura y emites otra con el RUC correcto.", modo: "total", solo: "01" },
  { c: "06", n: "Devolución total", d: "El cliente devolvió todo lo que compró.", modo: "total" },
  { c: "07", n: "Devolución por ítem", d: "Devolvió algunos productos, o parte de ellos. Eliges cuáles y cuántos.", modo: "cantidad" },
  { c: "05", n: "Descuento por ítem", d: "Rebajas un producto después de la venta. Pones cuánto descuentas en cada uno.", modo: "descuento" },
  { c: "09", n: "Disminución en el valor", d: "Bajó el precio pactado. Pones cuánto menos cuesta cada unidad.", modo: "rebaja" },
  { c: "04", n: "Descuento global", d: "Un descuento sobre toda la compra. Pones el monto, con IGV.", modo: "monto" },
  { c: "10", n: "Otros conceptos", d: "Otro ajuste que resta. Describes el concepto y pones el monto.", modo: "monto" },
];
let nc = null; // { d, comp, motivo }

function vistaNC(d) {
  const comp = d.comprobante;
  if (!comp) return `<p class="nota">No se pudo leer el detalle del comprobante.</p>`;
  nc = { d, comp, motivo: null };
  const serie = comp.serie[0] + "NC1";
  const motivos = MOTIVOS.filter((m) => !m.solo || m.solo === comp.tipo);
  return `<div class="nc">
  <p class="nota">Vas a corregir la <b>${esc(NOMBRES[comp.tipo])} ${esc(d.numero)}</b> (${soles(d.total)}) sin borrarla: se emite otro comprobante que resta.
    Va con la serie <code>${esc(serie)}</code> porque corrige una ${comp.tipo === "01" ? "factura (F)" : "boleta (B)"}.</p>
  <h3>1. ¿Qué pasó?</h3>
  <div class="nc-motivos" role="radiogroup" aria-label="Motivo" data-lupa="nc-motivo">
    ${motivos.map((m) => `<label class="nc-m"><input type="radio" name="ncm" value="${m.c}"><span class="nc-mt"><b>${esc(m.n)}</b> <code>${m.c}</code></span><span class="nc-md">${esc(m.d)}</span></label>`).join("")}
  </div>
  <div id="ncPaso2" hidden>
    <h3>2. Qué se resta</h3>
    <div id="ncDetalle"></div>
    <h3>3. Revisa y envía</h3>
    <div class="fila2">
      <label data-lupa="nc-serie">Serie<input value="${esc(serie)}" readonly></label>
      <label data-lupa="nc-des">Descripción del motivo<input id="ncDes" maxlength="250"></label>
    </div>
    <div class="totales" id="ncResumen" data-lupa="nc-resumen"></div>
    <p class="nota" id="ncAviso"></p>
    <button class="pri" type="button" id="ncEnviar" disabled>Firmar y enviar la nota de crédito</button>
    <p class="msg" id="mNC" role="status"></p>
  </div>
</div>`;
}

function ncDetalleHTML(m, comp) {
  const its = comp.items;
  if (m.modo === "total") return `<table class="nc-t"><thead><tr><th>Producto</th><th class="num">Cant.</th><th class="num">Precio</th><th class="num">Total</th></tr></thead><tbody>
    ${its.map((it) => `<tr><td>${esc(it.descripcion)}</td><td class="num">${it.cantidad}</td><td class="num">${soles(it.precio)}</td><td class="num">${soles(r2(it.cantidad * it.precio))}</td></tr>`).join("")}
    </tbody></table><p class="nota">Se resta todo: cada línea tal como se vendió.</p>`;
  if (m.modo === "monto") return `<div class="fila2">
    ${m.c === "10" ? `<label>Concepto<input id="ncConcepto" value="Bonificación por pronto pago" maxlength="250"></label>` : ""}
    <label>Monto que se resta (con IGV)<input id="ncMonto" type="number" min="0.01" step="0.01" placeholder="0.00"></label></div>
    <p class="nota">Va como una sola línea${m.c === "04" ? " «Descuento global»" : ""}. El IGV de la nota sale de ese monto ÷ 1,18.</p>`;
  const col = { cantidad: ["Vendió", "Devuelve"], descuento: ["Total línea", "Descuento S/"], rebaja: ["Precio", "Rebaja por unidad S/"] }[m.modo];
  return `<table class="nc-t"><thead><tr><th></th><th>Producto</th><th class="num">${col[0]}</th><th class="num">${col[1]}</th><th class="num">Resta</th></tr></thead><tbody>
    ${its.map((it, i) => {
      const ref = m.modo === "cantidad" ? it.cantidad : m.modo === "descuento" ? soles(r2(it.cantidad * it.precio)) : soles(it.precio);
      const max = m.modo === "cantidad" ? it.cantidad : m.modo === "descuento" ? r2(it.cantidad * it.precio) : it.precio;
      const ini = m.modo === "cantidad" ? it.cantidad : "";
      return `<tr data-i="${i}"><td><input type="checkbox" aria-label="Incluir ${esc(it.descripcion)}"></td><td>${esc(it.descripcion)}</td><td class="num">${ref}</td>
        <td class="num"><input type="number" min="0.01" max="${max}" step="${m.modo === "cantidad" ? "any" : "0.01"}" value="${ini}" disabled aria-label="${esc(col[1])}"></td><td class="num" data-resta>—</td></tr>`;
    }).join("")}</tbody></table>
    <p class="nota">${m.modo === "cantidad" ? "Marca lo que volvió y cuántas unidades." : m.modo === "descuento" ? "Marca el producto y cuánto le descuentas en total." : `Marca el producto y cuánto menos cuesta cada unidad: se multiplica por la cantidad vendida.`}</p>`;
}

// Arma las líneas de la nota según el motivo. Devuelve { items, problemas }.
function ncLineas() {
  const m = MOTIVOS.find((x) => x.c === nc.motivo), its = nc.comp.items, out = [], problemas = [];
  const linea = (it, extra) => Object.assign({ codigo: it.codigo, descripcion: it.descripcion, unidad: it.unidad, afectacion: it.afectacion,
    cantidad: it.cantidad, precio: it.precio }, extra);
  if (m.modo === "total") its.forEach((it) => out.push(linea(it, {})));
  if (m.modo === "monto") {
    const v = parseFloat($("#ncMonto").value);
    if (v > 0) out.push({ codigo: m.c === "04" ? "DSC" : "OTR", descripcion: m.c === "04" ? "Descuento global" : ($("#ncConcepto").value.trim() || "Otros conceptos"),
      cantidad: 1, precio: r2(v), afectacion: its.some((it) => (it.afectacion || "10") === "10") ? "10" : its[0].afectacion });
  }
  if (["cantidad", "descuento", "rebaja"].includes(m.modo)) {
    $("#ncDetalle").querySelectorAll("tr[data-i]").forEach((tr) => {
      const it = its[+tr.dataset.i], chk = tr.querySelector("[type=checkbox]"), inp = tr.querySelector("[type=number]");
      inp.disabled = !chk.checked;
      const v = parseFloat(inp.value), max = parseFloat(inp.max);
      let l = null;
      if (chk.checked && v > 0) {
        if (v > max + 1e-9) problemas.push(`${it.descripcion}: no puede pasar de ${m.modo === "cantidad" ? max : soles(max)}.`);
        if (m.modo === "cantidad") l = linea(it, { cantidad: v });
        if (m.modo === "descuento") l = linea(it, { descripcion: "Descuento: " + it.descripcion, cantidad: 1, precio: r2(v) });
        if (m.modo === "rebaja") l = linea(it, { precio: r2(v) });
      }
      tr.querySelector("[data-resta]").textContent = l ? soles(r2(l.cantidad * l.precio)) : "—";
      if (l) out.push(l);
    });
  }
  return { items: out, problemas };
}

function ncPrevia() {
  const enviar = $("#ncEnviar");
  if (!nc || !nc.motivo || !enviar) return;
  const { items, problemas } = ncLineas();
  let base = 0, igv = 0;
  for (const it of items) { const t = r2(it.cantidad * it.precio), b = (it.afectacion || "10") === "10" ? r2(t / 1.18) : t; base += b; igv += r2(t - b); }
  base = r2(base); igv = r2(igv);
  const total = r2(base + igv), queda = r2(nc.d.total - total);
  if (total > nc.d.total + 1e-9) problemas.push(`La nota (${soles(total)}) no puede restar más que el comprobante (${soles(nc.d.total)}).`);
  $("#ncResumen").innerHTML = `<span>Op. gravada que resta</span><span class="r">${soles(base)}</span><span>IGV que resta</span><span class="r">${soles(igv)}</span>
    <b>Total de la nota</b><b class="r">${soles(total)}</b><span>${esc(nc.d.numero)} queda en</span><span class="r">${soles(queda)}</span>`;
  $("#ncAviso").innerHTML = problemas.length ? `<span class="err">${problemas.map(esc).join("<br>")}</span>`
    : !items.length ? "Elige qué se resta para ver la nota." : nc.motivo === "01" ? "Al aceptarse, el comprobante original quedará <b>anulado</b>."
    : "Si ya emitiste otras notas para este comprobante, súmalas: entre todas no pueden pasar del total.";
  enviar.disabled = !items.length || problemas.length > 0;
}

$("#detCuerpo").addEventListener("change", (ev) => {
  if (ev.target.name !== "ncm" || !nc) return;
  nc.motivo = ev.target.value;
  const m = MOTIVOS.find((x) => x.c === nc.motivo);
  $("#ncPaso2").hidden = false;
  $("#ncDetalle").innerHTML = ncDetalleHTML(m, nc.comp);
  $("#ncDes").value = m.n.toUpperCase();
  $("#mNC").textContent = "";
  ncPrevia();
});
$("#detCuerpo").addEventListener("input", (ev) => { if (nc && nc.motivo && ev.target.closest("#ncDetalle")) ncPrevia(); });
$("#detCuerpo").addEventListener("click", async (ev) => {
  if (!ev.target.closest("#ncEnviar") || !nc) return;
  const b = $("#ncEnviar"), m = $("#mNC");
  const { items } = ncLineas();
  const des = $("#ncDes").value.trim() || MOTIVOS.find((x) => x.c === nc.motivo).n.toUpperCase();
  b.disabled = true; mensaje(m, "Firmando la nota y enviándola a SUNAT…");
  try {
    // Motivo 01 va por /anular: además de emitir la nota, marca el original como anulado.
    const r = nc.motivo === "01"
      ? await api(`api/documentos/${nc.d.id}/anular`, { method: "POST", json: { motivo: des } })
      : await api("api/comprobantes?enviar=true", { method: "POST", json: { tipo: "07", serie: nc.comp.serie[0] + "NC1", moneda: nc.comp.moneda,
          cliente: nc.comp.cliente, items, doc_afectado_tipo: nc.comp.tipo, doc_afectado_numero: nc.d.numero, cod_motivo: nc.motivo, des_motivo: des } });
    upsert(r, true);
    const bien = ["aceptado", "observado"].includes(r.estado);
    mensaje(m, `${r.numero}: ${ESTADOS[r.estado] || r.estado}${r.cdr ? " · " + r.cdr.descripcion : ""}${r.error ? " · " + r.error.mensaje : ""}`, bien ? "ok" : "err");
    if (bien) setTimeout(() => abrir(r.id, false, "xml"), 900);
  } catch (e) {
    mensaje(m, e.message + (e.detalles ? ": " + e.detalles.join("; ") : ""), "err");
    b.disabled = false;
  }
});

// ---------- XML legible ----------
async function xmlBonito(ruta) {
  try { return bonito(await api(ruta)); } catch (e) { return esc(e.message); }
}

function corto(s) { return /^[A-Za-z0-9+/=\s]{140,}$/.test(s) ? s.trim().slice(0, 64) + `… (${s.trim().length} caracteres en base64)` : s; }

// Cada etiqueta lleva en data-* su nombre, su padre, su abuelo, si está dentro de una línea y su valor: con eso la
// lupa (lupa.js) explica qué es y qué significa lo que trae.
const DS = "http://www.w3.org/2000/09/xmldsig#";
function bonito(texto) {
  const doc = new DOMParser().parseFromString(String(texto).replace(/…/g, ""), "application/xml");
  if (doc.querySelector("parsererror")) return esc(texto);
  const raiz = doc.documentElement.localName;
  const etq = (n, cierre) => `<span class="t">&lt;${cierre ? "/" : ""}${esc(n.nodeName)}</span>`;
  const elem = (x) => (x && x.nodeType === 1 ? x : null);
  const nodo = (n, nivel, linea) => {
    const pad = "  ".repeat(nivel);
    if (n.nodeType !== 1) return pad + esc(corto(n.nodeValue.trim()));
    const attrs = [...n.attributes].map((a) => ` <span class="a" data-at="${esc(a.name)}" data-x="${esc(n.nodeName)}" data-v="${esc(a.value)}">${esc(a.name)}</span>=<span class="v">"${esc(a.value)}"</span>`).join("");
    const hijos = [...n.childNodes].filter((c) => c.nodeType === 1 || ((c.nodeType === 3 || c.nodeType === 4) && c.nodeValue.trim()));
    const hoja = hijos.length === 1 && hijos[0].nodeType !== 1;
    const p = elem(n.parentNode), g = p && elem(p.parentNode);
    const datos = `data-x="${esc(n.nodeName)}" data-p="${esc(p ? p.localName : "")}" data-g="${esc(g ? g.localName : "")}" data-l="${linea ? "1" : ""}"`
      + ` data-r="${esc(raiz)}" data-ns="${n.namespaceURI === DS ? "ds" : ""}" data-v="${esc(hoja ? hijos[0].nodeValue.trim().slice(0, 300) : "")}"`;
    const enLinea = linea || n.localName === "InvoiceLine" || n.localName === "CreditNoteLine";
    let s;
    if (!hijos.length) s = `${pad}${etq(n)}${attrs}<span class="t">/&gt;</span>`;
    else if (hoja) s = `${pad}${etq(n)}${attrs}<span class="t">&gt;</span>${esc(corto(hijos[0].nodeValue.trim()))}${etq(n, true)}<span class="t">&gt;</span>`;
    else s = `${pad}${etq(n)}${attrs}<span class="t">&gt;</span>\n${hijos.map((h) => nodo(h, nivel + 1, enLinea)).join("\n")}\n${pad}${etq(n, true)}<span class="t">&gt;</span>`;
    const firma = n.localName === "Signature" && n.namespaceURI === DS;
    return `<span class="nx${firma ? " firma" : ""}" ${datos}>${s}</span>`;
  };
  return nodo(doc.documentElement, 0, false);
}

iniciar();
