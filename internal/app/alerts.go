package app

import (
	"database/sql"
	"net/http"
	"strings"
)

// A deleted monitor cannot produce a recovery sample. Close its outstanding
// incidents at the archive time without sending a recovery notification.
func closeArchivedMonitorAlerts(tx *sql.Tx) error {
	const affected = ` FROM alerts a JOIN monitors m ON m.id=a.resource_id
		WHERE a.resource_kind='monitor' AND a.state<>'resolved' AND m.deleted_at IS NOT NULL`
	if _, err := tx.Exec(`INSERT INTO alert_activity(alert_id,at,actor,message)
		SELECT a.id,m.deleted_at,'系统','监控已删除，告警自动关闭'` + affected); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE alerts SET state='resolved', recovered_at=m.deleted_at,
		version=alerts.version+1, silence_until=0 FROM monitors m WHERE alerts.resource_id=m.id
		AND alerts.resource_kind='monitor' AND alerts.state<>'resolved' AND m.deleted_at IS NOT NULL`)
	return err
}

func transitionAlert(tx *sql.Tx, fingerprint, kind string, resourceID int64, resource, title, description, severity string, active bool) error {
	var id int64
	e := tx.QueryRow("SELECT id FROM alerts WHERE fingerprint=? AND state <> 'resolved'", fingerprint).Scan(&id)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if active {
		if e == sql.ErrNoRows {
			res, e := tx.Exec("INSERT INTO alerts(fingerprint,resource_kind,resource_id,resource,title,description,severity,opened_at) VALUES(?,?,?,?,?,?,?,?)", fingerprint, kind, resourceID, resource, title, description, severity, now())
			if e != nil {
				return e
			}
			id, _ = res.LastInsertId()
			_, e = tx.Exec("INSERT INTO alert_activity(alert_id,at,actor,message) VALUES(?,?,?,?)", id, now(), "检测引擎", "达到阈值，创建告警："+description)
			if e != nil {
				return e
			}
			return queueAlertNotifications(tx, id, "opened", description)
		}
		_, e = tx.Exec("UPDATE alerts SET description=?,title=?,severity=? WHERE id=?", description, title, severity, id)
		return e
	}
	if e == sql.ErrNoRows {
		return nil
	}
	if _, e = tx.Exec("UPDATE alerts SET state='resolved',recovered_at=?,version=version+1 WHERE id=?", now(), id); e != nil {
		return e
	}
	_, e = tx.Exec("INSERT INTO alert_activity(alert_id,at,actor,message) VALUES(?,?,?,?)", id, now(), "检测引擎", "资源恢复正常："+description)
	if e != nil {
		return e
	}
	return queueAlertNotifications(tx, id, "resolved", description)
}
func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	out := []Alert{}
	rows, e := s.Store.reader().QueryContext(r.Context(), `SELECT a.id,a.resource_kind,a.resource_id,a.resource,a.title,a.description,a.severity,a.state,a.opened_at,a.recovered_at,coalesce(u.display_name,''),a.silence_until,a.version FROM alerts a LEFT JOIN users u ON u.id=a.ack_by ORDER BY a.state='resolved',a.opened_at DESC LIMIT 200`)
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		a := Alert{Activity: []Activity{}}
		if e = rows.Scan(&a.ID, &a.Kind, &a.ResourceID, &a.Resource, &a.Title, &a.Description, &a.Severity, &a.State, &a.Opened, &a.Recovered, &a.Owner, &a.SilenceUntil, &a.Version); e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, a)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}

	if len(out) == 0 || r.URL.Query().Get("compact") == "1" {
		return out, nil
	}
	byID := make(map[int64]*Alert, len(out))
	args := make([]any, len(out))
	for i := range out {
		byID[out[i].ID] = &out[i]
		args[i] = out[i].ID
	}
	query := `SELECT alert_id,at,actor,message FROM (
        SELECT alert_id,at,actor,message,ROW_NUMBER() OVER(PARTITION BY alert_id ORDER BY id DESC) AS rank
        FROM alert_activity WHERE alert_id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(out)), ",") + `)
    ) WHERE rank<=100 ORDER BY alert_id,rank`
	rows, e = s.Store.reader().QueryContext(r.Context(), query, args...)
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var id int64
		var activity Activity
		if e = rows.Scan(&id, &activity.At, &activity.Actor, &activity.Message); e != nil {
			rows.Close()
			return nil, e
		}
		byID[id].Activity = append(byID[id].Activity, activity)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}

	return out, nil
}
func (s *Server) alertActivity(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var exists int
	if err = s.Store.reader().QueryRowContext(r.Context(), "SELECT 1 FROM alerts WHERE id=?", id).Scan(&exists); err == sql.ErrNoRows {
		return nil, missing()
	} else if err != nil {
		return nil, err
	}
	rows, err := s.Store.reader().QueryContext(r.Context(), "SELECT at,actor,message FROM alert_activity WHERE alert_id=? ORDER BY id DESC LIMIT 100", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		if err = rows.Scan(&a.At, &a.Actor, &a.Message); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Server) ackAlert(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	return s.changeAlert(r, u, false)
}
func (s *Server) silenceAlert(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	return s.changeAlert(r, u, true)
}
func (s *Server) changeAlert(r *http.Request, u *User, silence bool) (any, error) {
	id, e := pathID(r)
	if e != nil {
		return nil, e
	}
	var in struct {
		Version int `json:"version"`
		Minutes int `json:"minutes"`
	}
	if e = decode(r, &in); e != nil {
		return nil, e
	}
	if silence && (in.Minutes < 0 || in.Minutes > 1440) {
		return nil, bad("静默时间范围为 0–1440 分钟")
	}
	e = s.Store.write(r.Context(), func(tx *sql.Tx) error {
		var version int
		var state string
		if e := tx.QueryRow("SELECT state,version FROM alerts WHERE id=?", id).Scan(&state, &version); e == sql.ErrNoRows {
			return missing()
		} else if e != nil {
			return e
		}
		if state == "resolved" {
			return bad("事件已恢复")
		}
		if version != in.Version {
			return conflict()
		}
		message := "确认并接手告警"
		if silence {
			until := int64(0)
			if in.Minutes > 0 {
				until = now() + int64(in.Minutes)*60000
			}
			if _, e := tx.Exec("UPDATE alerts SET silence_until=?,version=version+1 WHERE id=?", until, id); e != nil {
				return e
			}
			message = "调整事件静默时间"
		} else {
			if state == "acknowledged" {
				return bad("该事件已被认领，请刷新查看")
			}
			if _, e := tx.Exec("UPDATE alerts SET state='acknowledged',ack_by=?,ack_at=?,version=version+1 WHERE id=?", u.ID, now(), id); e != nil {
				return e
			}
		}
		if _, e := tx.Exec("INSERT INTO alert_activity(alert_id,at,actor,message) VALUES(?,?,?,?)", id, now(), u.Name, message); e != nil {
			return e
		}
		return auditRequest(tx, r, u.Name, message, idText(id))
	})
	return true, e
}

// Keep the badge consistent with the retained 200-event list without loading
// descriptions and activity histories on unrelated pages.
func (s *Server) alertSummary(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var count int
	err := s.Store.reader().QueryRowContext(r.Context(), `SELECT count(*) FROM (SELECT state FROM alerts ORDER BY state='resolved',opened_at DESC LIMIT 200) WHERE state<>'resolved'`).Scan(&count)
	return map[string]int{"open": count}, err
}
