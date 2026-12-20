package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestMapConfig(t *testing.T) {
	t.Setenv("SW_TILES", "off")
	t.Setenv("SW_INSTALLATIONS", `{"duo-s-01":[-0.5,0.2]}`)
	m, e := readMaps()
	if e != nil || m.Tiles != "" {
		t.Fatal(m, e)
	}
	a := service(t)
	a.locations = m
	put(t, a.db, fixture(t, "gateway_metadata"))
	if !strings.Contains(request(t, a, "nodes", 200), `"installation":[-0.5,0.2]`) {
		t.Fatal("missing installation")
	}
	for _, s := range []string{`{"a":[91,1]}`, `{"a":[1,-181]}`, `{"a":[1,null]}`, `{"a":[2]}`} {
		t.Setenv("SW_INSTALLATIONS", s)
		if _, e := readMaps(); e == nil {
			t.Fatal(s)
		}
	}
	t.Setenv("SW_INSTALLATIONS", "{}")
	t.Setenv("SW_TILES", osm)
	if _, e := readMaps(); e != nil {
		t.Fatal(e)
	}
	t.Setenv("SW_TILES", "https://example.org/{z}/{x}/{y}")
	t.Setenv("SW_TILE_CREDIT", "")
	if _, e := readMaps(); e == nil {
		t.Fatal("missing credit")
	}
	t.Setenv("SW_TILE_CREDIT", "Example")
	if _, e := readMaps(); e != nil {
		t.Fatal(e)
	}
}
func TestTrack(t *testing.T) {
	a := service(t)
	for i, at := range []int64{1000, 2000, 3000, 4000, 5000, 6000, 50000, 51000, 51000} {
		s := fixture(t, "ios_position")
		s.at = at
		s.seen = 60000
		s.key = fmt.Sprint(i)
		s.mode = "portable"
		if i == 0 {
			s.mode = "stationary"
		}
		if i == 3 {
			s.suspect = true
		}
		if i == 7 {
			s.session = "second"
		}
		s.data = fmt.Sprintf(`{"latitude_deg":%d,"longitude_deg":%d,"valid":true}`, i, -i)
		put(t, a.db, s, s)
	}
	path := "track?node=iphone6s-01&from=0&to=70000"
	var data []fix
	body := request(t, a, path, 200)
	if json.Unmarshal([]byte(body), &data) != nil || len(data) != 6 || data[0].Lat != 1 || data[0].Lon != -1 || data[1].Break || !data[2].Break || !data[4].Break || !data[5].Break {
		t.Fatal(body)
	}
	request(t, a, path+"&width=1", 400)
	request(t, a, "track?node=a&from=0&to=604800001", 400)
}

func TestStationaryDrift(t *testing.T) {
	a := service(t)
	for i := 0; i < 4; i++ {
		s := fixture(t, "ios_position")
		s.at = int64(10000 + i*1000)
		s.seen = s.at
		s.key = fmt.Sprint(i)
		*s.tick += int64(i * 1000)
		s.data = fmt.Sprintf(`{"latitude_deg":0.001%d,"longitude_deg":0.002,"valid":true}`, i)
		put(t, a.db, s)
	}
	if body := request(t, a, "track?node=iphone6s-01&from=0&to=20000", 200); strings.TrimSpace(body) != "[]" {
		t.Fatal(body)
	}
	if body := request(t, a, "nodes", 200); !strings.Contains(body, "0.0013") {
		t.Fatal(body)
	}
}
