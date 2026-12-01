package region

import (
	"strings"
	"testing"
	"time"
)

func TestEdgeTicketRoundTrip(t *testing.T) {
	token, err := SignEdgeTicket("region-key", EdgeClaims{
		Region: "eu", Workspace: "alice-app", Route: EdgeRouteCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := VerifyEdgeTicket("region-key", token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Region != "eu" || claims.Workspace != "alice-app" || claims.Route != EdgeRouteCode {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestEdgeTicketRejectsTamperAndWrongKey(t *testing.T) {
	token, err := SignEdgeTicket("region-key", EdgeClaims{
		Region: "eu", Workspace: "alice-app", Route: EdgeRouteTerminal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyEdgeTicket("other-key", token); err == nil {
		t.Fatal("wrong key accepted")
	}
	parts := strings.Split(token, ".")
	if _, err := VerifyEdgeTicket("region-key", parts[0]+"."+parts[1][:len(parts[1])-1]+"A"); err == nil {
		t.Fatal("tampered ticket accepted")
	}
}

func TestEdgeTicketExpires(t *testing.T) {
	token, err := SignEdgeTicket("region-key", EdgeClaims{
		Region: "eu", Workspace: "alice-app", Route: EdgeRouteDesktop,
		Expires: time.Now().Add(-time.Second).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyEdgeTicket("region-key", token); err == nil {
		t.Fatal("expired ticket accepted")
	}
}

func TestEdgeTicketRejectsPortOutOfRange(t *testing.T) {
	if _, err := SignEdgeTicket("region-key", EdgeClaims{
		Region: "eu", Workspace: "alice-app", Route: EdgeRoutePort, Port: 70000,
	}); err == nil {
		t.Fatal("out-of-range port accepted")
	}
}
