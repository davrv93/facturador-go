"use strict";
/* Modo lupa del visor: un laboratorio para aprender. Con la lupa encendida, al pasar el mouse por una etiqueta del
   XML, del SOAP, del CDR o por una parte del visor, aparece qué es, para qué sirve y qué significa el valor que trae.
   Se enciende con el botón 🔍 de la barra o con la tecla L. */
(() => {
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

  // ---------- catálogos de SUNAT que aparecen en los comprobantes ----------
  const CAT01 = { "01": "Factura", "03": "Boleta de venta", "07": "Nota de crédito", "08": "Nota de débito", "09": "Guía de remisión" };
  const CAT06 = { "0": "Sin documento", "1": "DNI", "4": "Carné de extranjería", "6": "RUC", "7": "Pasaporte", "A": "Cédula diplomática" };
  const CAT03 = { NIU: "unidad (bienes)", ZZ: "unidad (servicios)", KGM: "kilogramo", LTR: "litro", BX: "caja", MTR: "metro" };
  const CAT07 = { "10": "Gravado: paga IGV", "20": "Exonerado: no paga IGV por ley", "30": "Inafecto: fuera del IGV", "40": "Exportación" };
  const CAT05 = { "1000": "IGV (impuesto general a las ventas)", "1016": "IVAP", "2000": "ISC", "7152": "ICBPER (bolsas plásticas)",
    "9995": "Exportación", "9996": "Gratuito", "9997": "Exonerado", "9998": "Inafecto", "9999": "Otros tributos" };
  const CAT09 = { "01": "Anulación de la operación", "02": "Anulación por error en el RUC", "03": "Corrección por error en la descripción",
    "04": "Descuento global", "05": "Descuento por ítem", "06": "Devolución total", "07": "Devolución por ítem", "08": "Bonificación",
    "09": "Disminución en el valor", "10": "Otros conceptos", "13": "Corrección del monto pendiente de pago o de las fechas" };
  const CAT16 = { "01": "precio unitario, incluye el IGV", "02": "valor referencial (operación gratuita)" };
  const CAT51 = { "0101": "Venta interna", "0200": "Exportación de bienes", "1001": "Operación sujeta a detracción" };
  const CAT52 = { "1000": "el monto total en letras", "1002": "«transferencia gratuita»", "2006": "«operación sujeta a detracción»" };
  const de = (cat, v, sufijo = "") => (cat[v] ? `<code>${esc(v)}</code> → ${esc(cat[v])}${sufijo}` : `<code>${esc(v)}</code>`);
  const enLinea = (c) => c.linea === "1";
  const raizCDR = (c) => c.raiz === "ApplicationResponse";

  // ---------- etiquetas del XML ----------
  // Cada entrada devuelve { t: título, d: explicación, v: lectura del valor }. c = contexto: p (padre), g (abuelo),
  // linea ("1" si está dentro de una línea), raiz (Invoice, CreditNote, ApplicationResponse, Envelope) y v (valor).
  const X = {
    Invoice: () => ({ t: "Factura o boleta (UBL 2.1)", d: "SUNAT usa el mismo formato para las dos. Las distingue cbc:InvoiceTypeCode." }),
    CreditNote: () => ({ t: "Nota de crédito (UBL 2.1)", d: "Un comprobante que resta de otro ya aceptado. No borra nada: corrige." }),
    UBLExtensions: () => ({ t: "Extensiones", d: "Espacio reservado del estándar. SUNAT pide que la firma digital vaya aquí adentro." }),
    UBLExtension: () => X.UBLExtensions(),
    ExtensionContent: () => ({ t: "Contenido de la extensión", d: "Aquí se pega la firma digital (ds:Signature). Va al inicio del documento." }),
    UBLVersionID: (c) => ({ t: "Versión de UBL", d: raizCDR(c) ? "El CDR de SUNAT usa UBL 2.0." : "Versión del estándar internacional UBL. Para comprobantes de SUNAT: 2.1." }),
    CustomizationID: (c) => ({ t: "Versión de la estructura SUNAT", d: raizCDR(c) ? "Versión de la constancia." : "Cómo SUNAT adapta UBL: qué campos pide y con qué reglas. Hoy es la 2.0." }),
    ID: (c) => {
      const p = c.p, g = c.g;
      if (p === "Invoice" || p === "CreditNote") return { t: "Serie y número", d: "La serie (4 caracteres) y el correlativo. La primera letra dice qué es: F = factura, B = boleta. El número nunca se repite dentro de la serie.", v: `<code>${esc(c.v)}</code>` };
      if (p === "Signature") return { t: "Identificador de la firma", d: "Un nombre para la firma. Por convención: SIGN + RUC." };
      if (p === "SellersItemIdentification") return { t: "Código del producto", d: "Tu código interno (SKU). Opcional, pero ayuda a cruzar con tu inventario." };
      if (p === "InvoiceLine" || p === "CreditNoteLine") return { t: "Número de línea", d: "1, 2, 3… en orden. Cada producto es una línea." };
      if (p === "TaxScheme") return { t: "Código del tributo", d: "Catálogo 05 de SUNAT.", v: de(CAT05, c.v) };
      if (p === "RegistrationAddress") return { t: "Ubigeo", d: "Código del INEI del distrito: 2 dígitos de departamento, 2 de provincia y 2 de distrito.", v: c.v === "150101" ? "<code>150101</code> → Lima, Lima, Lima" : `<code>${esc(c.v)}</code>` };
      if (p === "PaymentTerms") return { t: "Forma de pago", d: "Marca el bloque de forma de pago. Es obligatoria en las facturas." };
      if (p === "InvoiceDocumentReference") return { t: "Comprobante afectado", d: "Serie y número del comprobante que esta nota corrige.", v: `<code>${esc(c.v)}</code>` };
      if (p === "DocumentReference") return { t: "Comprobante evaluado", d: "El comprobante al que se refiere esta constancia." };
      if (p === "RecipientParty") return { t: "Cliente del comprobante", d: "Tipo de documento y número del cliente, unidos con un guion.", v: `<code>${esc(c.v)}</code>` };
      if (p === "ReceiverParty") return { t: "A quién responde SUNAT", d: "El RUC de tu empresa: la constancia es para ti." };
      if (p === "ApplicationResponse") return { t: "Número de la constancia", d: "El identificador que SUNAT le pone a su respuesta." };
      if (p === "PartyIdentification") {
        if (c.v === "20131312955") return { t: "RUC de SUNAT", d: "20131312955 es el RUC de SUNAT: quien firma la constancia." };
        if (g === "SignatoryParty") return { t: "RUC de quien firma", d: "El firmante es el emisor: su RUC." };
        return { t: "Documento", d: "Número de documento de la empresa o persona." };
      }
      return { t: "Identificador", d: "Un código que identifica al elemento que lo contiene." };
    },
    IssueDate: (c) => raizCDR(c) ? { t: "Fecha del comprobante", d: "La fecha y hora del comprobante que SUNAT evaluó." }
      : { t: "Fecha de emisión", d: "Año-mes-día. SUNAT revisa que no se envíe fuera de plazo; en beta no lo exige." },
    IssueTime: () => ({ t: "Hora de emisión", d: "Hora local de Lima, con segundos." }),
    InvoiceTypeCode: (c) => ({ t: "Tipo de comprobante", d: "Catálogo 01 de SUNAT. Junto con la serie, dice si es boleta o factura.", v: de(CAT01, c.v) }),
    Note: (c) => raizCDR(c) ? { t: "Observación de SUNAT", d: "El comprobante se aceptó, pero SUNAT avisa algo que debes corregir en los siguientes.", v: `<code>${esc(c.v)}</code>` }
      : { t: "Leyenda", d: "Un texto que exige SUNAT. La 1000 es el total en letras y es obligatoria.", v: `<code>${esc(c.v)}</code>` },
    DocumentCurrencyCode: (c) => ({ t: "Moneda", d: "Código ISO 4217. Todos los montos del comprobante van en esta moneda.", v: c.v === "PEN" ? "<code>PEN</code> → soles" : c.v === "USD" ? "<code>USD</code> → dólares" : `<code>${esc(c.v)}</code>` }),
    Signature: (c) => c.ns === "ds"
      ? (raizCDR(c) ? { t: "Firma de SUNAT", d: "SUNAT firma su constancia: prueba que la respuesta es auténtica. En beta pone un texto de relleno en vez de una firma real." }
        : { t: "Firma digital (XMLDSig)", d: "Prueba quién emitió el comprobante y que nadie lo cambió después de firmar. Se calcula con la llave privada del certificado." })
      : { t: "Datos del firmante", d: "Quién firma y dónde está su firma: cbc:URI apunta a la ds:Signature de arriba." },
    SignedInfo: () => ({ t: "Lo que se firma", d: "No se firma el XML directamente: se firma este bloque, que contiene el resumen (DigestValue) del documento." }),
    CanonicalizationMethod: () => ({ t: "Forma canónica (C14N)", d: "Una sola forma de escribir el XML (espacios, comillas, orden de atributos). Así el resumen da siempre igual en tu servidor y en SUNAT." }),
    SignatureMethod: () => ({ t: "Algoritmo de la firma", d: "RSA con SHA-1: el que pide SUNAT." }),
    Reference: () => ({ t: "Qué parte se firma", d: "URI vacío significa «el documento entero»." }),
    Transforms: () => ({ t: "Transformaciones", d: "Lo que se le hace al XML antes de sacar el resumen." }),
    Transform: () => ({ t: "Firma envolvente", d: "enveloped-signature: se quita la propia firma antes de calcular el resumen. Si no, nunca cuadraría." }),
    DigestMethod: () => ({ t: "Algoritmo del resumen", d: "SHA-1: convierte todo el XML en 20 bytes." }),
    DigestValue: () => ({ t: "El resumen (hash)", d: "SHA-1 del XML en forma canónica, en base64. Es el «hash» que sale en el PDF. Si cambias una letra después de firmar, deja de coincidir y SUNAT rechaza con el código 2335." }),
    SignatureValue: (c) => raizCDR(c) ? { t: "Valor de la firma de SUNAT", d: "En beta es un texto de relleno; en producción, la firma real de SUNAT." }
      : { t: "Valor de la firma", d: "El SignedInfo cifrado con la llave privada del certificado. Solo quien tiene el .pfx puede producirlo." },
    KeyInfo: () => ({ t: "Llave pública", d: "Con qué verificar la firma." }),
    X509Data: () => X.KeyInfo(),
    X509Certificate: () => ({ t: "Certificado público", d: "El certificado digital del emisor en base64. SUNAT lo usa para comprobar la firma. No contiene la llave privada." }),
    X509IssuerSerial: () => ({ t: "Emisor y serie del certificado", d: "Identifican el certificado con el que firmó SUNAT." }),
    X509IssuerName: () => X.X509IssuerSerial(), X509SerialNumber: () => X.X509IssuerSerial(),
    SignatoryParty: () => ({ t: "El firmante", d: "La empresa que firma." }),
    PartyIdentification: () => ({ t: "Identificación", d: "El documento (RUC o DNI) de la empresa o persona." }),
    PartyName: () => ({ t: "Nombre", d: "Nombre de la empresa." }),
    Name: (c) => c.p === "TaxScheme" ? { t: "Nombre del tributo", d: "IGV, ISC, ICBPER…" }
      : c.v === "SUNAT" ? { t: "SUNAT", d: "Quien firma la constancia." } : { t: "Nombre comercial", d: "El nombre con el que te conocen. La razón social va en cbc:RegistrationName." },
    DigitalSignatureAttachment: () => ({ t: "Dónde está la firma", d: "Enlaza estos datos con la firma digital." }),
    ExternalReference: () => X.DigitalSignatureAttachment(),
    URI: () => ({ t: "Referencia a la firma", d: "# + el Id de la ds:Signature. Así se sabe qué firma corresponde a este firmante." }),
    AccountingSupplierParty: () => ({ t: "Emisor", d: "Tu empresa: quien vende y emite el comprobante." }),
    AccountingCustomerParty: () => ({ t: "Cliente", d: "Quien compra (el adquirente). En boletas puede ir sin documento si es menos de S/ 700." }),
    Party: () => ({ t: "Datos de la parte", d: "Documento, nombre y dirección de la empresa o persona." }),
    PartyLegalEntity: () => ({ t: "Datos legales", d: "Razón social y domicilio fiscal." }),
    RegistrationName: (c) => ({ t: c.g === "AccountingCustomerParty" || c.p === "AccountingCustomerParty" ? "Nombre del cliente" : "Razón social", d: "El nombre legal, tal como figura en SUNAT o en el DNI." }),
    RegistrationAddress: () => ({ t: "Domicilio fiscal", d: "La dirección registrada en SUNAT." }),
    AddressTypeCode: () => ({ t: "Código de establecimiento", d: "El local que emite. 0000 = domicilio fiscal; los anexos tienen su propio código en SUNAT." }),
    CityName: () => ({ t: "Provincia", d: "En UBL de SUNAT, CityName es la provincia." }),
    CountrySubentity: () => ({ t: "Departamento", d: "En UBL de SUNAT, CountrySubentity es el departamento." }),
    District: () => ({ t: "Distrito", d: "El distrito." }),
    AddressLine: () => ({ t: "Dirección", d: "Calle y número." }), Line: () => X.AddressLine(),
    Country: () => ({ t: "País", d: "Código ISO del país: PE = Perú." }), IdentificationCode: () => X.Country(),
    Contact: () => ({ t: "Contacto", d: "Teléfono o correo de la empresa. Opcional." }), Telephone: () => X.Contact(),
    PaymentTerms: () => ({ t: "Forma de pago", d: "Contado o Crédito. Obligatoria en facturas: si es a crédito, también van las cuotas y sus fechas." }),
    PaymentMeansID: (c) => ({ t: "Contado o crédito", d: "Cómo se paga la factura.", v: `<code>${esc(c.v)}</code>` }),
    TaxTotal: (c) => enLinea(c) ? { t: "Impuestos de la línea", d: "El IGV de este producto." } : { t: "Impuestos del comprobante", d: "El resumen de todos los tributos." },
    TaxAmount: (c) => enLinea(c) ? { t: "IGV de la línea", d: "Base de la línea × 18 %." } : { t: "IGV total", d: "La suma del IGV de todas las líneas.", v: `S/ <code>${esc(c.v)}</code>` },
    TaxSubtotal: () => ({ t: "Un tributo con su base", d: "Monto sobre el que se calcula, monto del impuesto y qué tributo es." }),
    TaxableAmount: (c) => ({ t: "Base imponible", d: enLinea(c) ? "El valor de la línea sin IGV: sobre esto se calcula el 18 %." : "La operación gravada: el total sin IGV.", v: `S/ <code>${esc(c.v)}</code>` }),
    TaxCategory: () => ({ t: "Categoría del impuesto", d: "Tasa, tipo de afectación y tributo." }),
    TaxScheme: () => ({ t: "Qué tributo es", d: "Catálogo 05: 1000 = IGV." }),
    TaxTypeCode: () => ({ t: "Código internacional", d: "VAT = impuesto al valor agregado, el nombre internacional del IGV." }),
    Percent: () => ({ t: "Tasa", d: "18 %: 16 % de IGV + 2 % de impuesto de promoción municipal." }),
    TaxExemptionReasonCode: (c) => ({ t: "Afectación al IGV", d: "Catálogo 07: si la línea paga IGV o no, y por qué.", v: de(CAT07, c.v) }),
    LegalMonetaryTotal: () => ({ t: "Totales", d: "Lo que se cobra, con y sin impuestos." }),
    LineExtensionAmount: (c) => enLinea(c) ? { t: "Valor de venta de la línea", d: "Cantidad × valor unitario, sin IGV.", v: `S/ <code>${esc(c.v)}</code>` }
      : { t: "Valor de venta", d: "La suma de las líneas sin IGV.", v: `S/ <code>${esc(c.v)}</code>` },
    TaxInclusiveAmount: (c) => ({ t: "Precio de venta", d: "Total con IGV.", v: `S/ <code>${esc(c.v)}</code>` }),
    PayableAmount: (c) => ({ t: "Importe total", d: "Lo que paga el cliente (o lo que se resta, en una nota de crédito).", v: `S/ <code>${esc(c.v)}</code>` }),
    InvoiceLine: () => ({ t: "Línea del comprobante", d: "Un producto o servicio: cantidad, precios e impuestos." }),
    CreditNoteLine: () => ({ t: "Línea de la nota", d: "Lo que se resta de un producto: cantidad devuelta o monto rebajado." }),
    InvoicedQuantity: (c) => ({ t: "Cantidad vendida", d: "Con su unidad de medida (atributo unitCode).", v: `<code>${esc(c.v)}</code>` }),
    CreditedQuantity: (c) => ({ t: "Cantidad que se resta", d: "Lo que se devuelve o se rebaja de esta línea.", v: `<code>${esc(c.v)}</code>` }),
    PricingReference: () => ({ t: "Precio de referencia", d: "Aquí va el precio con IGV que vio el cliente." }),
    AlternativeConditionPrice: () => X.PricingReference(),
    PriceAmount: (c) => c.p === "AlternativeConditionPrice"
      ? { t: "Precio unitario con IGV", d: "Lo que paga el cliente por unidad.", v: `S/ <code>${esc(c.v)}</code>` }
      : { t: "Valor unitario sin IGV", d: "Precio ÷ 1,18. Puede llevar hasta 10 decimales; el redondeo se hace en los totales.", v: `S/ <code>${esc(c.v)}</code>` },
    PriceTypeCode: (c) => ({ t: "Tipo de precio", d: "Catálogo 16.", v: de(CAT16, c.v) }),
    Item: () => ({ t: "El producto", d: "Descripción y código." }),
    Description: (c) => c.p === "DiscrepancyResponse" ? { t: "Descripción del motivo", d: "Texto libre que explica la corrección." }
      : c.p === "Response" ? { t: "Respuesta de SUNAT", d: "El veredicto en palabras." }
      : { t: "Descripción", d: "Lo que se vende, como lo verá el cliente." },
    SellersItemIdentification: () => ({ t: "Código del vendedor", d: "Tu código interno del producto." }),
    Price: () => ({ t: "Valor unitario", d: "El precio por unidad sin IGV." }),
    DiscrepancyResponse: () => ({ t: "Por qué existe esta nota", d: "Qué comprobante corrige y por qué motivo (catálogo 09)." }),
    ReferenceID: (c) => c.p === "DiscrepancyResponse" ? { t: "Comprobante que se corrige", d: "Serie y número del comprobante afectado.", v: `<code>${esc(c.v)}</code>` }
      : { t: "Comprobante evaluado", d: "El comprobante al que responde SUNAT.", v: `<code>${esc(c.v)}</code>` },
    ResponseCode: (c) => {
      if (c.p === "DiscrepancyResponse") return { t: "Motivo de la nota", d: "Catálogo 09. Define cómo se lee la nota: devolución, descuento, anulación…", v: de(CAT09, c.v) };
      const n = parseInt(c.v, 10);
      const lectura = n === 0 ? "aceptado" : n >= 4000 ? "aceptado con observaciones" : n >= 2000 ? "rechazado: corrige y emite con otro número" : "excepción: SUNAT no lo procesó, se puede reenviar";
      return { t: "Código de respuesta", d: "0 = aceptado · 0100–1999 = excepción (reenviar) · 2000–3999 = rechazo · 4000 en adelante = observación.", v: `<code>${esc(c.v)}</code> → ${lectura}` };
    },
    BillingReference: () => ({ t: "Referencia al comprobante", d: "Enlaza la nota con la factura o boleta que corrige." }),
    InvoiceDocumentReference: () => X.BillingReference(),
    DocumentTypeCode: (c) => ({ t: "Tipo del comprobante afectado", d: "Catálogo 01.", v: de(CAT01, c.v) }),
    // CDR
    ApplicationResponse: () => ({ t: "Constancia de recepción (CDR)", d: "La respuesta oficial de SUNAT, firmada por SUNAT. Guárdala: es tu prueba de que el comprobante fue aceptado." }),
    ResponseDate: () => ({ t: "Fecha de la respuesta", d: "Cuándo respondió SUNAT." }),
    ResponseTime: () => ({ t: "Hora de la respuesta", d: "Hora en que SUNAT evaluó el comprobante." }),
    SenderParty: () => ({ t: "Quién responde", d: "SUNAT." }),
    ReceiverParty: () => ({ t: "Para quién es", d: "Tu empresa." }),
    DocumentResponse: () => ({ t: "El veredicto", d: "Qué comprobante evaluó SUNAT y qué decidió." }),
    Response: () => X.DocumentResponse(),
    DocumentReference: () => ({ t: "Comprobante evaluado", d: "Serie y número." }),
    RecipientParty: () => ({ t: "Cliente", d: "El cliente del comprobante evaluado." }),
    // SOAP
    Envelope: () => ({ t: "Sobre SOAP", d: "Así se habla con el servicio web de SUNAT (billService): un XML con cabecera y cuerpo, por HTTPS." }),
    Header: () => ({ t: "Cabecera", d: "Lleva las credenciales: RUC, usuario y clave SOL." }),
    Security: () => ({ t: "WS-Security", d: "El estándar con el que SUNAT pide las credenciales dentro del mensaje." }),
    UsernameToken: () => ({ t: "Usuario y clave", d: "Las credenciales SOL de la empresa." }),
    Username: (c) => ({ t: "RUC + usuario SOL", d: "Pegados, sin espacio. Así SUNAT sabe qué empresa envía.", v: `<code>${esc(c.v)}</code>` }),
    Password: () => ({ t: "Clave SOL", d: "Viaja dentro de HTTPS. Aquí se tapa con puntos: el servidor nunca la guarda en el registro." }),
    Body: () => ({ t: "Cuerpo", d: "La operación que se le pide a SUNAT." }),
    sendBill: () => ({ t: "sendBill", d: "Envío síncrono: mandas un comprobante y SUNAT responde en el acto con el CDR. Este servidor no usa la cola (sendSummary con ticket)." }),
    fileName: (c) => {
      const m = /^(\d{11})-(\d{2})-([A-Z0-9]{4})-(\d+)\.zip$/.exec(c.v || "");
      return { t: "Nombre del ZIP", d: "RUC-TIPO-SERIE-NÚMERO.zip. Tiene que coincidir con el XML de adentro.",
        v: m ? `RUC <code>${m[1]}</code> · ${esc(CAT01[m[2]] || m[2])} · serie <code>${m[3]}</code> · número <code>${m[4]}</code>` : "" };
    },
    contentFile: () => ({ t: "El ZIP en base64", d: "El XML firmado, comprimido en ZIP y convertido a texto (base64). SUNAT solo acepta el XML comprimido." }),
    sendBillResponse: () => ({ t: "Respuesta de sendBill", d: "SUNAT devuelve el CDR." }),
    applicationResponse: () => ({ t: "El CDR comprimido", d: "La constancia en ZIP y en base64. El servidor la descomprime y la lee: está en la pestaña CDR." }),
    Fault: () => ({ t: "Error SOAP", d: "SUNAT no pudo procesar el envío. faultcode trae el código y faultstring, el mensaje." }),
    faultcode: () => ({ t: "Código del error", d: "Busca el número en la lista de códigos de SUNAT para saber qué corregir." }),
    faultstring: () => ({ t: "Mensaje del error", d: "La explicación de SUNAT." }),
  };

  const ATRIBUTOS = {
    listID: (c) => ({ t: "Tipo de operación", d: "Catálogo 51.", v: de(CAT51, c.v) }),
    languageLocaleID: (c) => ({ t: "Código de la leyenda", d: "Catálogo 52: qué dice la nota.", v: de(CAT52, c.v) }),
    schemeID: (c) => ({ t: "Tipo de documento", d: "Catálogo 06: cómo se identifica la empresa o persona.", v: de(CAT06, c.v) }),
    currencyID: (c) => ({ t: "Moneda del monto", d: "Cada monto dice en qué moneda está.", v: c.v === "PEN" ? "<code>PEN</code> → soles" : `<code>${esc(c.v)}</code>` }),
    unitCode: (c) => ({ t: "Unidad de medida", d: "Catálogo 03 (códigos internacionales UN/ECE).", v: de(CAT03, c.v) }),
    Id: () => ({ t: "Id de la firma", d: "El nombre de esta firma. cac:Signature la busca con # + este Id." }),
    URI: () => ({ t: "Qué se firma", d: "Vacío = el documento entero." }),
    Algorithm: (c) => {
      const v = c.v || "";
      const lect = /c14n|xml-c14n/i.test(v) ? "forma canónica C14N" : /rsa-sha1/.test(v) ? "RSA con SHA-1" : /enveloped/.test(v) ? "firma envolvente: se excluye a sí misma"
        : /sha1$/.test(v) ? "resumen SHA-1" : /sha256/.test(v) ? "SHA-256" : "";
      return { t: "Algoritmo", d: "La dirección identifica el algoritmo (es un nombre, no se visita).", v: lect ? esc(lect) : "" };
    },
    Type: () => ({ t: "Tipo de clave", d: "PasswordText: la clave va como texto, protegida por HTTPS." }),
    xmlns: (c) => ({ t: "Espacio de nombres", d: "Dice qué estándar define estas etiquetas.", v: /CreditNote/.test(c.v) ? "nota de crédito UBL 2.1" : /Invoice/.test(c.v) ? "factura UBL 2.1" : /ApplicationResponse/.test(c.v) ? "respuesta (CDR) UBL" : "" }),
    "xmlns:cbc": () => ({ t: "cbc: componentes básicos", d: "Etiquetas que llevan un solo valor: un monto, una fecha, un código." }),
    "xmlns:cac": () => ({ t: "cac: componentes agregados", d: "Etiquetas que agrupan otras: un cliente, una línea, un impuesto." }),
    "xmlns:ext": () => ({ t: "ext: extensiones", d: "Donde va la firma digital." }),
    "xmlns:ds": () => ({ t: "ds: firma digital", d: "El estándar XMLDSig del W3C." }),
    "xmlns:sac": () => ({ t: "sac: componentes de SUNAT", d: "Etiquetas propias de SUNAT que UBL no trae." }),
    "xmlns:soapenv": () => ({ t: "soapenv: sobre SOAP", d: "El estándar del mensaje." }),
    "xmlns:wsse": () => ({ t: "wsse: WS-Security", d: "Credenciales dentro del mensaje." }),
    "xmlns:ser": () => ({ t: "ser: servicio de SUNAT", d: "Las operaciones de billService (sendBill, getStatus…)." }),
  };

  // ---------- partes del visor ----------
  const UI = {
    amb: { t: "Ambiente", d: "Beta = pruebas: SUNAT responde igual, pero los comprobantes no valen. Producción = de verdad." },
    cert: { t: "Certificado digital", d: "Con él se firma cada comprobante. En beta sirve el de prueba; en producción, el de tu empresa (.pfx)." },
    vivo: { t: "En vivo (SSE)", d: "El servidor avisa cada cambio de estado sin que recargues la página: Server-Sent Events." },
    lupa: { t: "Modo lupa", d: "Pasa el mouse por cualquier parte, sobre todo por las etiquetas del XML. Se enciende y se apaga con la tecla L." },
    tipo: { t: "Boleta o factura", d: "Boleta: consumidor final, con DNI o sin documento. Factura: a una empresa con RUC, que la usa para su crédito fiscal." },
    tdoc: { t: "Documento del cliente", d: "Catálogo 06: DNI (1), RUC (6) o sin documento (0, solo boletas de menos de S/ 700)." },
    ndoc: { t: "Número de documento", d: "DNI: 8 dígitos. RUC: 11 dígitos, empieza con 10, 15, 16, 17 o 20." },
    cliente: { t: "Nombre o razón social", d: "Va en cbc:RegistrationName del cliente." },
    items: { t: "Productos", d: "El precio va con IGV, como en la góndola. El servidor separa la base y el impuesto." },
    totales: { t: "Totales", d: "Op. gravada = total ÷ 1,18. IGV = total − op. gravada. Se calcula línea por línea y se redondea a 2 decimales." },
    enviar: { t: "Enviar al firmar", d: "Si lo desmarcas, solo se firma: puedes ver el XML antes de enviarlo." },
    emitir: { t: "Firmar y enviar", d: "Valida → toma el número → arma el XML → lo firma → lo comprime en ZIP → lo envía por SOAP → lee el CDR. Mira cada paso en la pestaña Recorrido." },
    certificado: { t: "Certificado digital", d: "Un archivo .pfx con la llave privada y el certificado público. La llave firma; el certificado permite verificar." },
    webhooks: { t: "Webhooks", d: "Avisos que el servidor manda a tu tienda cuando cambia un estado. Van firmados con HMAC para que la tienda sepa que son auténticos." },
    comprobantes: { t: "Comprobantes", d: "Todo lo emitido. Haz clic en uno para verlo por dentro: XML, CDR, PDF y SOAP." },
    eventos: { t: "Emisor de status", d: "Cada cambio de estado, en el momento en que ocurre." },
    recibidos: { t: "La tienda recibió", d: "Los avisos que llegaron a la tienda de demostración, con la firma HMAC verificada." },
    "tab-recorrido": { t: "Recorrido", d: "El viaje del comprobante: registrado → firmado → enviando → aceptado." },
    "tab-xml": { t: "XML firmado", d: "El comprobante tal como lo recibe SUNAT. Con la lupa, pasa el mouse por cada etiqueta." },
    "tab-cdr": { t: "CDR", d: "La constancia de recepción: la respuesta oficial de SUNAT." },
    "tab-pdf": { t: "PDF", d: "La representación impresa: lo que se le entrega al cliente, con QR y hash." },
    "tab-soap": { t: "SOAP", d: "El mensaje exacto que viajó a SUNAT y su respuesta." },
    "tab-nc": { t: "Nota de crédito", d: "Corrige este comprobante sin borrarlo: devolución, descuento o anulación." },
    hash: { t: "Hash", d: "El DigestValue de la firma: un resumen del XML. Sale en el PDF; si alguien altera el XML, ya no coincide." },
    "nc-serie": { t: "Serie de la nota", d: "Empieza con la misma letra que el comprobante que corrige: F para facturas, B para boletas." },
    "nc-motivo": { t: "Motivo (catálogo 09)", d: "Va en cbc:ResponseCode. Le dice a SUNAT qué tipo de corrección es." },
    "nc-des": { t: "Descripción del motivo", d: "Texto libre. Va en cbc:Description, junto al código del motivo." },
    "nc-resumen": { t: "Lo que resta la nota", d: "La nota lleva su propio IGV: resta la base y el impuesto en la misma proporción." },
    "nc-elegir": { t: "Nota de crédito", d: "Solo se corrige un comprobante que SUNAT ya aceptó. Elige cuál." },
  };
  const ESTADO = {
    registrado: "Validado y con número, todavía sin firmar.", firmado: "XML armado y firmado. Falta enviarlo a SUNAT.",
    enviando: "Viajando a SUNAT por SOAP.", pendiente_envio: "SUNAT no respondió: el servidor reintentará solo.",
    aceptado: "SUNAT lo aceptó (CDR código 0). Ya vale.", observado: "Aceptado, pero con observaciones: corrige en los siguientes.",
    rechazado: "SUNAT lo rechazó (código 2000–3999). Ese número no se reutiliza: emite otro.", error: "Algo falló antes de llegar a SUNAT.",
    anulado: "Corregido por una nota de crédito de anulación. Sigue existiendo, pero ya no vale.",
  };

  function explicar(el) {
    const at = el.dataset.at;
    const c = { p: el.dataset.p || "", g: el.dataset.g || "", linea: el.dataset.l || "", raiz: el.dataset.r || "", v: el.dataset.v || "", ns: el.dataset.ns || "" };
    if (at !== undefined) {
      const f = ATRIBUTOS[at] || (at.startsWith("xmlns:") ? () => ({ t: at, d: "Declara un prefijo de espacio de nombres." }) : null);
      return f ? Object.assign({ etq: `${el.dataset.x} @${at}` }, f(c)) : null;
    }
    if (el.dataset.x) {
      const nombre = el.dataset.x, local = nombre.includes(":") ? nombre.split(":")[1] : nombre;
      const f = X[local];
      if (f) return Object.assign({ etq: nombre }, f(c));
      const pre = nombre.split(":")[0];
      return { etq: nombre, t: pre === "cac" ? "Componente agregado" : pre === "cbc" ? "Componente básico" : "Etiqueta", d: pre === "cac" ? "Agrupa otras etiquetas." : "Lleva un valor." };
    }
    if (el.dataset.lupa) return UI[el.dataset.lupa] ? Object.assign({ etq: "" }, UI[el.dataset.lupa]) : null;
    const e = [...el.classList].find((k) => k.startsWith("e-"));
    if (e) { const k = e.slice(2); return { etq: "", t: "Estado: " + el.textContent.trim(), d: ESTADO[k] || "" }; }
    return null;
  }

  // ---------- la lupa ----------
  const tip = document.createElement("div");
  tip.id = "lupaTip"; tip.setAttribute("role", "tooltip"); tip.hidden = true;
  document.body.appendChild(tip);
  const boton = document.getElementById("bLupa");
  let activo = false, foco = null;
  const SEL = "[data-at],[data-x],[data-lupa],.estado";

  function encender(on) {
    activo = on;
    document.body.classList.toggle("lupa", on);
    if (boton) boton.setAttribute("aria-pressed", String(on));
    if (!on) ocultar();
    try { localStorage.setItem("fgo_lupa", on ? "1" : ""); } catch (e) { /* sin almacenamiento */ }
  }
  function ocultar() { tip.hidden = true; if (foco) foco.classList.remove("lupa-foco"); foco = null; }
  function mostrar(el, x, y) {
    const info = explicar(el);
    if (!info) return ocultar();
    if (foco !== el) {
      if (foco) foco.classList.remove("lupa-foco");
      foco = el; el.classList.add("lupa-foco");
      tip.innerHTML = `${info.etq ? `<div class="lt-etq">${esc(info.etq)}</div>` : ""}<b>${esc(info.t)}</b><p>${esc(info.d)}</p>${info.v ? `<p class="lt-v">Aquí: ${info.v}</p>` : ""}`;
    }
    // Dentro de un <dialog> modal, la ventanita tiene que vivir en el diálogo para quedar por encima.
    const dlg = document.querySelector("dialog[open]");
    const casa = dlg || document.body;
    if (tip.parentNode !== casa) casa.appendChild(tip);
    tip.hidden = false;
    const w = tip.offsetWidth, h = tip.offsetHeight;
    const left = x + 18 + w > innerWidth - 8 ? Math.max(8, x - w - 14) : x + 18;
    const top = y + 18 + h > innerHeight - 8 ? Math.max(8, y - h - 14) : y + 18;
    tip.style.left = left + "px"; tip.style.top = top + "px";
  }
  document.addEventListener("mousemove", (ev) => {
    if (!activo) return;
    const el = ev.target.closest && ev.target.closest(SEL);
    if (!el || el.id === "lupaTip") return ocultar();
    mostrar(el, ev.clientX, ev.clientY);
  });
  document.addEventListener("mouseleave", ocultar);
  document.addEventListener("keydown", (ev) => {
    if ((ev.key === "l" || ev.key === "L") && !ev.ctrlKey && !ev.metaKey && !ev.altKey && !/INPUT|TEXTAREA|SELECT/.test(document.activeElement?.tagName || "")) encender(!activo);
    if (ev.key === "Escape" && activo && !tip.hidden) ocultar();
  });
  if (boton) boton.addEventListener("click", () => encender(!activo));
  try { if (localStorage.getItem("fgo_lupa") === "1") encender(true); } catch (e) { /* sin almacenamiento */ }
  window.Lupa = { encender, activo: () => activo, CAT09 };
})();
