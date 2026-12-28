package diga

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
)

// service は、DIGA が公開している UPnP の窓口の1つです。
type service struct{ port, path, urn string }

var (
	contentDirectory   = service{"60606", "/Server0/CDS_control", "urn:schemas-upnp-org:service:ContentDirectory:2"}
	scheduledRecording = service{"60606", "/Server0/SRS_control", "urn:schemas-upnp-org:service:ScheduledRecording:1"}
	avTransport        = service{"60607", "/Server1/AVT_control", "urn:schemas-upnp-org:service:AVTransport:1"}
)

type arg struct{ name, value string }

// soap はアクションを1回だけ呼び、応答の中の要素を out に入れます。
func (in *Integration) soap(ctx context.Context, s service, action string, args []arg, out any) error {
	var body bytes.Buffer
	body.WriteString(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&body, `<u:%s xmlns:u="%s">`, action, s.urn)
	for _, a := range args {
		fmt.Fprintf(&body, "<%s>", a.name)
		xml.EscapeText(&body, []byte(a.value))
		fmt.Fprintf(&body, "</%s>", a.name)
	}
	fmt.Fprintf(&body, `</u:%s></s:Body></s:Envelope>`, action)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+in.host+":"+s.port+s.path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+s.urn+"#"+action+`"`)
	res, err := in.http.Do(req)
	if err != nil {
		return fmt.Errorf("DIGA につながりません。電源と LAN を確かめてください: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		Body struct {
			Inner []byte `xml:",innerxml"`
			Fault *struct {
				Code        string `xml:"detail>UPnPError>errorCode"`
				Description string `xml:"detail>UPnPError>errorDescription"`
			} `xml:"Fault"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(b, &envelope); err != nil {
		return fmt.Errorf("DIGA の応答を解釈できません (%s): %w", res.Status, err)
	}
	if f := envelope.Body.Fault; f != nil {
		return fmt.Errorf("DIGA が %s を断りました (%s %s)", action, f.Code, f.Description)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("DIGA が %s を断りました (%s)", action, res.Status)
	}
	if out == nil {
		return nil
	}
	return xml.Unmarshal(envelope.Body.Inner, out)
}
