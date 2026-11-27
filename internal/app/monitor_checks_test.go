package app

import (
	"testing"
)

func TestMonitorBatchCheckSubmitsSelectionAndMergesActiveJobs(t *testing.T) {
	s, ts, c := fixture(t)
	t.Logf("HTTP fixture listening on %s", ts.Listener.Addr())
	mustSQL(t, s, `WITH RECURSIVE ids(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM ids WHERE n<41)
		INSERT INTO monitors(id,name,type,target,group_name,interval_seconds,timeout_seconds)
		SELECT n,'Certificate '||n,'SSL','example.com:443','test',86400,3 FROM ids`)
	mustSQL(t, s, "UPDATE monitors SET enabled=0 WHERE id=40")
	mustSQL(t, s, "UPDATE monitors SET enabled=0,deleted_at=1 WHERE id=41")
	first := decodeValue[map[string]string](t, c.call("POST", "/monitors/1/checks", nil, 202))
	ids := make([]string, 0, 41)
	ids = append(ids, "40", "41")
	for i := int64(1); i <= 39; i++ {
		ids = append(ids, idText(i))
	}
	result := decodeValue[monitorCheckBatchResult](t, c.call("POST", "/monitors/checks", map[string]any{"ids": ids}, 202))
	if result.Submitted != 39 || result.Error == nil || result.Error.Key != "检测已暂停" || result.Error.Message == "" {
		t.Fatalf("unexpected partial result: %+v", result)
	}
	result = decodeValue[monitorCheckBatchResult](t, c.call("POST", "/monitors/checks", map[string]any{"ids": ids[2:]}, 202))
	if result.Submitted != 39 || result.Error != nil {
		t.Fatalf("unexpected duplicate submission result: %+v", result)
	}
	var queued, scheduled int
	var firstJob int64
	if err := s.Store.DB.QueryRow("SELECT count(*) FROM jobs WHERE state='queued'").Scan(&queued); err != nil || queued != 39 {
		t.Fatalf("queued %d jobs, want 39: %v", queued, err)
	}
	if err := s.Store.DB.QueryRow("SELECT id FROM jobs WHERE monitor_id=1").Scan(&firstJob); err != nil || idText(firstJob) != first["jobId"] {
		t.Fatalf("batch replaced active job %s with %d: %v", first["jobId"], firstJob, err)
	}
	if err := s.Store.DB.QueryRow("SELECT count(*) FROM monitors WHERE next_check>0").Scan(&scheduled); err != nil || scheduled != 39 {
		t.Fatalf("rescheduled %d targets, want 39: %v", scheduled, err)
	}
	c.call("POST", "/monitors/checks", map[string]any{"ids": []string{"41", "40"}}, 404)
	c.call("POST", "/monitors/checks", map[string]any{"ids": []string{"40", "41"}}, 422)
}

func TestMonitorBatchCheckRequiresPermissionAndRollsBackStorageFailure(t *testing.T) {
	s, ts, c := fixture(t)
	mustSQL(t, s, `INSERT INTO monitors(id,name,type,target,group_name,interval_seconds,timeout_seconds)
		VALUES(1,'first','TCP','example.com:443','',60,3),(2,'second','TCP','example.com:443','',60,3)`)
	for _, ids := range [][]string{
		{}, {"1", "1"}, {"01"}, {"9223372036854775808"}, make([]string, 501),
	} {
		c.call("POST", "/monitors/checks", map[string]any{"ids": ids}, 422)
	}
	input := map[string]any{"ids": []string{"1", "2"}}
	client(t, ts.URL).call("POST", "/monitors/checks", input, 401)
	c.call("POST", "/users", userInput{Username: "reader", Name: "Reader", Password: "Read-password-123!", Roles: []string{"3"}}, 201)
	reader := client(t, ts.URL)
	reader.login("reader", "Read-password-123!")
	reader.call("POST", "/monitors/checks", input, 403)
	csrf := c.csrf
	c.csrf = ""
	c.call("POST", "/monitors/checks", input, 403)
	c.csrf = csrf

	mustSQL(t, s, "CREATE TRIGGER reject_job BEFORE INSERT ON jobs WHEN NEW.monitor_id=2 BEGIN SELECT RAISE(ABORT,'test rollback'); END")
	c.call("POST", "/monitors/checks", input, 500)
	var jobs, scheduled int
	if err := s.Store.DB.QueryRow("SELECT count(*),(SELECT count(*) FROM monitors WHERE next_check>0) FROM jobs").Scan(&jobs, &scheduled); err != nil || jobs != 0 || scheduled != 0 {
		t.Fatalf("failed request left %d jobs and %d updated schedules: %v", jobs, scheduled, err)
	}
}

func TestMonitorBatchCheckHonorsSharedQueueLimit(t *testing.T) {
	s, _, c := fixture(t)
	mustSQL(t, s, `WITH RECURSIVE ids(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM ids WHERE n<257)
		INSERT INTO monitors(id,name,type,target,group_name,interval_seconds,timeout_seconds)
		SELECT n,'Monitor '||n,'TCP','example.com:443','test',60,3 FROM ids`)
	mustSQL(t, s, "INSERT INTO jobs(monitor_id,created_at) SELECT id,1 FROM monitors WHERE id<=255")
	result := decodeValue[monitorCheckBatchResult](t, c.call("POST", "/monitors/checks", map[string]any{"ids": []string{"1", "256", "257"}}, 202))
	if result.Submitted != 2 || result.Error == nil || result.Error.Key != "检测队列已满，请稍后重试" {
		t.Fatalf("unexpected queue capacity result: %+v", result)
	}
	var queued int
	if err := s.Store.DB.QueryRow("SELECT count(*) FROM jobs WHERE state='queued'").Scan(&queued); err != nil || queued != 256 {
		t.Fatalf("queued %d jobs, want 256: %v", queued, err)
	}
	c.call("POST", "/monitors/checks", map[string]any{"ids": []string{"257"}}, 429)
	c.call("POST", "/monitors/257/checks", nil, 429)
}
