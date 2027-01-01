package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

const (
	JobAccepted     = "accepted"
	JobRunning      = "running"
	JobExited       = "exited"
	JobStopped      = "stopped"
	JobTimedOut     = "timed_out"
	JobLaunchFailed = "launch_failed"
)

var (
	ErrJobNotFound      = errors.New("no job with that ID in this working directory")
	ErrJobAmbiguous     = errors.New("job ID prefix matches more than one job; use more characters")
	ErrJobSettled       = errors.New("job already has a recorded ending")
	ErrJobReceiptExists = errors.New("job request already accepted")
	ErrJobRequestReused = errors.New("job request ID already used with different input")
)

type JobRequest struct {
	Workspace              string
	CommandSHA256          string
	Timeout                time.Duration
	RequestID, Fingerprint string
	RunID                  string
}

type JobSettlement struct {
	State            string
	ExitCode         *int
	OutputBytes      int64
	OutputIncomplete bool
}

type JobRecord struct {
	ID, Workspace, Instance string
	RunID                   string
	CommandSHA256           string
	Timeout                 time.Duration
	State                   string
	PID                     int
	ExitCode                *int
	OutputBytes             int64
	OutputIncomplete        bool
	AcceptedAt, StartedAt   time.Time
	StopRequestedAt         time.Time
	EndedAt                 time.Time
	Live                    bool
}

func (r JobRecord) Settled() bool { return r.State != JobAccepted && r.State != JobRunning }

type JobOwner struct {
	ID   string
	s    *Store
	lock *os.File
}

func jobLock(id string) string { return "jobs/" + id + ".lock" }

func (s *Store) AcceptJob(ctx context.Context, r JobRequest) (*JobOwner, error) {
	if r.Workspace == "" || r.CommandSHA256 == "" || r.Timeout <= 0 {
		return nil, fmt.Errorf("history: incomplete job: %w", ErrInvalid)
	}
	if (r.RequestID == "") != (r.Fingerprint == "") {
		return nil, fmt.Errorf("history: incomplete job receipt: %w", ErrInvalid)
	}
	if err := s.root.MkdirAll("jobs", 0o700); err != nil {
		return nil, fsError("cannot create the jobs directory", err)
	}
	id := s.newID()
	lock, err := lockTry(s.root, jobLock(id))
	if err != nil {
		return nil, err
	}
	err = s.writeTx(ctx, "accept job", func(q *sqldb.Queries, now int64) error {
		if r.RequestID != "" {
			if _, readErr := q.GetJobReceipt(ctx, sqldb.GetJobReceiptParams{Workspace: r.Workspace, RequestID: r.RequestID}); readErr == nil {
				return refuse(ErrJobReceiptExists)
			} else if !errors.Is(readErr, sql.ErrNoRows) {
				return readErr
			}
		}
		if insertErr := q.InsertJob(ctx, sqldb.InsertJobParams{
			ID: id, Workspace: r.Workspace, InstanceID: s.instance,
			CommandSha256: r.CommandSHA256, TimeoutNs: int64(r.Timeout), AcceptedAt: now, RunID: r.RunID,
		}); insertErr != nil {
			return insertErr
		}
		if r.RequestID == "" {
			return nil
		}
		return q.InsertJobReceipt(ctx, sqldb.InsertJobReceiptParams{
			Workspace: r.Workspace, RequestID: r.RequestID, Fingerprint: r.Fingerprint, JobID: id,
		})
	})
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return &JobOwner{ID: id, s: s, lock: lock}, nil
}

func (s *Store) JobByReceipt(ctx context.Context, workspace, requestID, fingerprint string) (JobRecord, error) {
	r, err := s.q.GetJobReceipt(ctx, sqldb.GetJobReceiptParams{Workspace: workspace, RequestID: requestID})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return JobRecord{}, nil
	case err != nil:
		return JobRecord{}, storageError("read job receipt", err)
	case r.Fingerprint != fingerprint:
		return JobRecord{}, ErrJobRequestReused
	default:
		return s.Job(ctx, workspace, r.JobID)
	}
}

func (o *JobOwner) Started(ctx context.Context, pid int) error {
	return o.s.writeTx(ctx, "start job", func(q *sqldb.Queries, now int64) error {
		p := int64(pid)
		n, err := q.StartJob(ctx, sqldb.StartJobParams{Pid: nullInt(&p), StartedAt: nullInt(&now), ID: o.ID})
		if err == nil && n != 1 {
			return refuse(fmt.Errorf("history: %w", ErrJobSettled))
		}
		return err
	})
}

func (o *JobOwner) StopRequested(ctx context.Context) (bool, error) {
	row, err := o.s.q.GetJob(ctx, o.ID)
	if err != nil {
		return false, storageError("read job", err)
	}
	return row.StopRequestedAt.Valid, nil
}

func (o *JobOwner) Settle(ctx context.Context, st JobSettlement) error {
	switch st.State {
	case JobExited, JobStopped, JobTimedOut, JobLaunchFailed:
	default:
		return fmt.Errorf("history: not a job ending: %w", ErrInvalid)
	}
	return o.s.writeTx(ctx, "settle job", func(q *sqldb.Queries, now int64) error {
		p := sqldb.SettleJobParams{State: st.State, OutputBytes: nullInt(&st.OutputBytes), EndedAt: nullInt(&now), ID: o.ID}
		if st.ExitCode != nil {
			code := int64(*st.ExitCode)
			p.ExitCode = nullInt(&code)
		}
		if st.OutputIncomplete {
			p.OutputIncomplete = 1
		}
		n, err := q.SettleJob(ctx, p)
		if err == nil && n != 1 {
			return refuse(fmt.Errorf("history: %w", ErrJobSettled))
		}
		return err
	})
}

func (o *JobOwner) Close() error {
	if err := o.lock.Close(); err != nil {
		return fmt.Errorf("history: release job lock: %w", ErrStorage)
	}
	return nil
}

func (s *Store) Jobs(ctx context.Context, workspace string) ([]JobRecord, error) {
	rows, _, err := s.listJobs(ctx, workspace, -1)
	return rows, err
}

func (s *Store) RecentJobs(ctx context.Context, workspace string, limit int) ([]JobRecord, bool, error) {
	return s.listJobs(ctx, workspace, int64(limit))
}

func (s *Store) listJobs(ctx context.Context, workspace string, limit int64) ([]JobRecord, bool, error) {
	if workspace == "" {
		return nil, false, fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	rowLimit := limit
	if limit > 0 {
		rowLimit++
	}
	rows, err := s.q.ListJobs(ctx, sqldb.ListJobsParams{Workspace: workspace, RowLimit: rowLimit})
	if err != nil {
		return nil, false, storageError("list jobs", err)
	}
	truncated := limit > 0 && int64(len(rows)) > limit
	if truncated {
		rows = rows[:limit]
	}
	out := make([]JobRecord, len(rows))
	for i, row := range rows {
		if out[i], err = s.jobRecord(ctx, row); err != nil {
			return nil, false, err
		}
	}
	return out, truncated, nil
}

func (s *Store) Job(ctx context.Context, workspace, id string) (JobRecord, error) {
	if workspace == "" {
		return JobRecord{}, fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	id = strings.ToLower(id)
	if len(id) < minPrefix || len(id) > idLen || strings.Trim(id, "0123456789abcdef") != "" {
		return JobRecord{}, fmt.Errorf("history: %w", ErrJobNotFound)
	}
	ids, err := s.q.FindJob(ctx, sqldb.FindJobParams{Workspace: workspace, Low: id, High: id + "g"})
	if err != nil {
		return JobRecord{}, storageError("find job", err)
	}
	switch len(ids) {
	case 0:
		return JobRecord{}, fmt.Errorf("history: %w", ErrJobNotFound)
	case 1:
	default:
		return JobRecord{}, fmt.Errorf("history: %w", ErrJobAmbiguous)
	}
	row, err := s.q.GetJob(ctx, ids[0])
	if err != nil {
		return JobRecord{}, storageError("read job", err)
	}
	return s.jobRecord(ctx, row)
}

func (s *Store) RequestJobStop(ctx context.Context, workspace, id string) (JobRecord, error) {
	r, err := s.Job(ctx, workspace, id)
	if err != nil || r.Settled() {
		return r, err
	}
	err = s.writeTx(ctx, "request job stop", func(q *sqldb.Queries, now int64) error {
		_, werr := q.RequestJobStop(ctx, sqldb.RequestJobStopParams{StopRequestedAt: nullInt(&now), ID: r.ID})
		return werr
	})
	if err != nil {
		return r, err
	}
	return s.Job(ctx, workspace, r.ID)
}

// The owner settles before it releases the lock, so a row that reads as
// unsettled and then has no owner is read once more.
func (s *Store) jobRecord(ctx context.Context, row sqldb.Job) (JobRecord, error) {
	r := toJobRecord(row)
	if r.Settled() {
		return r, nil
	}
	live, err := s.jobLive(r.ID)
	if err != nil || live {
		r.Live = live
		return r, err
	}
	row, err = s.q.GetJob(ctx, r.ID)
	if err != nil {
		return r, storageError("read job", err)
	}
	return toJobRecord(row), nil
}

func (s *Store) jobLive(id string) (bool, error) {
	lock, err := lockTry(s.root, jobLock(id))
	if errors.Is(err, ErrConflict) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if err := lock.Close(); err != nil {
		return false, fmt.Errorf("history: release job lock: %w", ErrStorage)
	}
	return false, nil
}

func toJobRecord(row sqldb.Job) JobRecord {
	r := JobRecord{
		RunID: row.RunID, ID: row.ID, Workspace: row.Workspace, Instance: row.InstanceID,
		CommandSHA256: row.CommandSha256, Timeout: time.Duration(row.TimeoutNs), State: row.State,
		PID: int(row.Pid.Int64), OutputBytes: row.OutputBytes.Int64, OutputIncomplete: row.OutputIncomplete != 0,
		AcceptedAt: time.Unix(0, row.AcceptedAt), StartedAt: nullTime(row.StartedAt),
		StopRequestedAt: nullTime(row.StopRequestedAt), EndedAt: nullTime(row.EndedAt),
	}
	if row.ExitCode.Valid {
		code := int(row.ExitCode.Int64)
		r.ExitCode = &code
	}
	return r
}

func nullTime(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.Unix(0, v.Int64)
}
