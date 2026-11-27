package app

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/lorvanto/monitor-go/locales"
)

type monitorCheckRejection struct {
	Key     string `json:"key"`
	Message string `json:"message"`
}

type monitorCheckBatchResult struct {
	Submitted int                    `json:"submitted"`
	Error     *monitorCheckRejection `json:"error,omitempty"`
}

func (s *Server) manualCheck(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	job, err := s.enqueue(r.Context(), id)
	return map[string]string{"jobId": idText(job)}, err
}

func (s *Server) manualChecks(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	ids, err := parseMonitorIDs(in.IDs)
	if err != nil {
		return nil, err
	}
	jobs, rejection, err := s.enqueueChecks(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	result := monitorCheckBatchResult{Submitted: len(jobs)}
	if rejection != nil {
		key := rejection.Message
		result.Error = &monitorCheckRejection{Key: key, Message: locales.Text(w.Header().Get("Content-Language"), key)}
	}
	return result, nil
}

func (s *Server) enqueue(ctx context.Context, id int64) (int64, error) {
	jobs, _, err := s.enqueueChecks(ctx, []int64{id})
	if err != nil {
		return 0, err
	}
	return jobs[0], nil
}

func (s *Server) enqueueChecks(ctx context.Context, ids []int64) ([]int64, *apiError, error) {
	jobs := make([]int64, 0, len(ids))
	var firstRejection *apiError
	err := s.Store.write(ctx, func(tx *sql.Tx) error {
		var active int
		if err := tx.QueryRow("SELECT count(*) FROM jobs WHERE state IN ('queued','running')").Scan(&active); err != nil {
			return err
		}
		at := now()
		for _, id := range ids {
			job, err := enqueueMonitorCheck(tx, id, at, &active)
			if err == nil {
				jobs = append(jobs, job)
				continue
			}
			// Expected rejections happen before writes for this target. A
			// storage failure rolls back every write in the transaction.
			rejection, ok := err.(*apiError)
			if !ok {
				return err
			}
			if firstRejection == nil {
				firstRejection = rejection
			}
		}
		if len(jobs) == 0 && firstRejection != nil {
			return firstRejection
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return jobs, firstRejection, nil
}

func enqueueMonitorCheck(tx *sql.Tx, id, at int64, active *int) (int64, error) {
	var enabled bool
	if err := tx.QueryRow("SELECT enabled FROM monitors WHERE id=? AND deleted_at IS NULL", id).Scan(&enabled); err == sql.ErrNoRows {
		return 0, missing()
	} else if err != nil {
		return 0, err
	}
	if !enabled {
		return 0, bad("检测已暂停")
	}
	if *active >= 256 {
		return 0, &apiError{429, "检测队列已满，请稍后重试"}
	}
	res, err := tx.Exec("INSERT OR IGNORE INTO jobs(monitor_id,created_at) VALUES(?,?)", id, at)
	if err != nil {
		return 0, err
	}
	added, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	*active += int(added)
	var job int64
	if err = tx.QueryRow("SELECT id FROM jobs WHERE monitor_id=? AND state IN ('queued','running')", id).Scan(&job); err != nil {
		return 0, err
	}
	_, err = tx.Exec("UPDATE monitors SET next_check=?+interval_seconds*1000 WHERE id=?", at, id)
	return job, err
}
