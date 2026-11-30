// Package web empotra el visor (HTML, CSS y JS) dentro del binario: un solo archivo que desplegar.
package web

import "embed"

// FS contiene index.html, app.css, app.js y lupa.js.
//
//go:embed index.html app.css app.js lupa.js
var FS embed.FS
