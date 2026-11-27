package app

import "testing"

func TestCertificateWarningDefaultAndExplicitValuesPersist(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO monitors(id,name,type,target,group_name,interval_seconds,timeout_seconds)
		VALUES(1,'Default certificate warning','SSL','default.example.com:443','',86400,10);
		INSERT INTO monitors(id,name,type,target,group_name,interval_seconds,timeout_seconds,ssl_days)
		VALUES(2,'Existing certificate warning','SSL','existing.example.com:443','',86400,10,14),
		(3,'Custom certificate warning','SSL','custom.example.com:443','',86400,10,30);`)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err = OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[int]int{1: 5, 2: 14, 3: 30} {
		var days int
		if err = s.DB.QueryRow("SELECT ssl_days FROM monitors WHERE id=?", id).Scan(&days); err != nil || days != want {
			t.Fatalf("certificate %d: warning lead=%d, want %d; error=%v", id, days, want, err)
		}
	}
}
