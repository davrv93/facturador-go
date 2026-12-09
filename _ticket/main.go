package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"facturador/internal/sunat"
)

func main() {
	c := sunat.NuevoCliente(sunat.BetaFE, "20000000001", "MODDATOS", "moddatos"); c.HTTP.Timeout = 240 * time.Second
	s, err := c.ConsultarTicket(context.Background(), os.Args[1])
	fmt.Println("statusCode:", s.Codigo, "fault:", s.Fault, "err:", err)
	if s.CDR != nil { fmt.Println("CDR:", s.CDR.Codigo, s.CDR.Descripcion, s.CDR.Notas) }
	if len(os.Args) > 2 && s.CdrZip != nil { os.WriteFile(os.Args[2], s.CdrZip, 0o644) }
}
