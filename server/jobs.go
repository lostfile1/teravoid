package main

// The job board: players post paid requests ("build me a bridge here, 200
// credits") and other players take them.
//
// The reward leaves the poster's pocket the moment the job is posted and is
// held by the board, so a worker never has to trust that the money exists.
// It goes to the worker when the poster approves the work, or by itself
// three days after the worker reports it finished if the poster says
// nothing. Kept in data/jobs.json.

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	jobEscrow     = "@jobs" // the board's own account, where posted rewards wait
	jobMaxText    = 120
	jobMaxPosted  = 5                   // open jobs one player may have posted
	jobMaxTaken   = 3                   // jobs one player may be working on
	jobMaxOpen    = 200                 // on one server
	jobPostEvery  = 10 * time.Second    // between posts from one player
	jobOpenFor    = 14 * 24 * time.Hour // a job nobody takes is withdrawn, and refunded
	jobAutoPay    = 72 * time.Hour      // silence after "done" counts as approval
	jobListLines  = 15
	jobStateOpen  = "open"
	jobStateTaken = "taken"
	jobStateDone  = "done" // the worker says it is finished; waiting for the poster
)

type job struct {
	ID         int
	Text       string
	Reward     int64
	Poster     string // key
	PosterName string
	Worker     string `json:",omitempty"`
	WorkerName string `json:",omitempty"`
	State      string
	Cx, Cz     int64 // where the poster stood: where the work is
	X, Y, Z    float32
	Posted     int64
	Taken      int64 `json:",omitempty"`
	Done       int64 `json:",omitempty"` // when the worker last reported it finished
	Claimed    bool  `json:",omitempty"` // has ever been reported finished: the poster can no longer just cancel
}

type jobBook struct {
	Next   int
	Jobs   []*job
	loaded bool
}

func (s *server) jobsPath() string { return filepath.Join(s.dir, "jobs.json") }

func (s *server) jobBoard() *jobBook {
	if !s.jobs.loaded {
		s.jobs.loaded = true
		loadJSON(s.jobsPath(), &s.jobs)
		if s.jobs.Next < 1 {
			s.jobs.Next = 1
		}
	}
	return &s.jobs
}

func (s *server) saveJobs() { saveJSON(s.jobsPath(), &s.jobs) }

func (s *server) jobByID(text string) *job {
	id, err := strconv.Atoi(strings.TrimPrefix(text, "#"))
	if err != nil {
		return nil
	}
	for _, j := range s.jobBoard().Jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func (s *server) removeJob(j *job) {
	b := s.jobBoard()
	for i, x := range b.Jobs {
		if x == j {
			b.Jobs = append(b.Jobs[:i], b.Jobs[i+1:]...)
			break
		}
	}
	s.saveJobs()
}

// jobLine is a job in one line, for lists.
func (s *server) jobLine(j *job) string {
	state := ""
	switch j.State {
	case jobStateTaken:
		state = "  [taken by " + j.WorkerName + "]"
	case jobStateDone:
		state = "  [" + j.WorkerName + " says it is finished]"
	}
	return fmt.Sprintf("#%d  %s  %s  - by %s, at chunk %d, %d, %s%s", j.ID, s.money(j.Reward), j.Text, j.PosterName, j.Cx, j.Cz, ago(time.Unix(j.Posted, 0)), state)
}

// payJob gives the held reward to the worker and closes the job.
func (s *server) payJob(j *job, how string) string {
	s.acct(j.Worker, "")
	if problem := s.transfer(jobEscrow, j.Worker, j.Reward, fmt.Sprintf("job #%d: %s", j.ID, j.Text)); problem != "" {
		return problem
	}
	s.note(j.Worker, fmt.Sprintf("job #%d (%s) is approved%s: %s is yours", j.ID, j.Text, how, s.money(j.Reward)))
	s.removeJob(j)
	return ""
}

// refundJob gives the held reward back to the poster and closes the job.
func (s *server) refundJob(j *job, why string) {
	s.acct(j.Poster, "")
	if s.transfer(jobEscrow, j.Poster, j.Reward, fmt.Sprintf("job #%d %s", j.ID, why)) == "" {
		s.note(j.Poster, fmt.Sprintf("job #%d (%s) %s: %s came back to you", j.ID, j.Text, why, s.money(j.Reward)))
	}
	s.removeJob(j)
}

// jobsTick withdraws jobs nobody took and pays the ones whose poster went quiet. Once a minute.
func (s *server) jobsTick() {
	if !s.ecoReady() {
		return
	}
	now := time.Now()
	for _, j := range append([]*job(nil), s.jobBoard().Jobs...) {
		switch {
		case j.State == jobStateOpen && now.Sub(time.Unix(j.Posted, 0)) > jobOpenFor:
			s.refundJob(j, "was not taken in two weeks and was withdrawn")
		case j.State == jobStateDone && now.Sub(time.Unix(j.Done, 0)) > jobAutoPay:
			if s.payJob(j, ", as the poster did not answer in three days") == "" {
				s.note(j.Poster, fmt.Sprintf("job #%d (%s) was paid to %s: three days passed after they reported it finished", j.ID, j.Text, j.WorkerName))
			}
		}
	}
}

// jobCommand is /jobs and /job.
func (s *server) jobCommand(p *player, f []string, text string) {
	if !s.ecoReady() {
		s.tell(p, "the job board needs the economy, which is switched off on this server")
		return
	}
	b := s.jobBoard()
	me := p.nick + "#" + p.tag
	sub := ""
	if len(f) > 1 {
		sub = strings.ToLower(f[1])
	}
	usage := func() {
		s.tell(p, "/jobs lists the open jobs; /jobs mine the ones you posted or took")
		s.tell(p, "/job post <reward> <what you want done>   post a job where you stand; the reward is held until you approve the work")
		s.tell(p, "/job <number>   details      /job take <number>      /job go <number>   (teleport there)")
		s.tell(p, "worker: /job done <number> when finished, /job drop <number> to give it up")
		s.tell(p, "poster: /job pay <number> to approve and pay, /job reject <number> to send it back, /job cancel <number>")
	}
	if f[0] == "/jobs" {
		mine := sub == "mine"
		var list []*job
		for _, j := range b.Jobs {
			if (mine && (j.Poster == p.fp || j.Worker == p.fp)) || (!mine && j.State == jobStateOpen) {
				list = append(list, j)
			}
		}
		if len(list) == 0 {
			if mine {
				s.tell(p, "you have not posted or taken any job.   /job post <reward> <what you want done> posts one")
			} else {
				s.tell(p, "no open jobs right now.   /job post <reward> <what you want done> posts one where you stand")
			}
			return
		}
		sort.Slice(list, func(i, k int) bool { return list[i].Posted > list[k].Posted })
		if mine {
			s.tell(p, fmt.Sprintf("your jobs (%d):", len(list)))
		} else {
			word := "open jobs"
			if len(list) == 1 {
				word = "open job"
			}
			s.tell(p, fmt.Sprintf("%d %s, newest first.   /job take <number> takes one; /job <number> shows more", len(list), word))
		}
		for i, j := range list {
			if i >= jobListLines {
				s.tell(p, fmt.Sprintf("  ...and %d more", len(list)-i))
				break
			}
			s.tell(p, "  "+s.jobLine(j))
		}
		return
	}
	// /job ...
	if sub == "" || sub == "help" {
		usage()
		return
	}
	if sub == "post" {
		if len(f) < 4 {
			s.tell(p, "usage: /job post <reward> <what you want done>   like: /job post 200 build a bridge over this river")
			return
		}
		if time.Since(p.lastJob) < jobPostEvery {
			s.tell(p, "one job every few seconds, please")
			return
		}
		reward, ok := parseAmount(f[2])
		if !ok {
			s.tell(p, "the reward is a whole number, like /job post 200 build a bridge")
			return
		}
		// everything after the reward, as typed
		what := strings.TrimSpace(text)
		for _, word := range f[:3] {
			what = strings.TrimSpace(strings.TrimPrefix(what, word))
		}
		what = cleanText(what, jobMaxText, false)
		if what == "" {
			s.tell(p, "say what you want done")
			return
		}
		posted, open := 0, 0
		for _, j := range b.Jobs {
			open++
			if j.Poster == p.fp {
				posted++
			}
		}
		switch {
		case posted >= jobMaxPosted:
			s.tell(p, fmt.Sprintf("you already have %d jobs on the board; pay or cancel one first", posted))
			return
		case open >= jobMaxOpen:
			s.tell(p, "the job board is full")
			return
		}
		s.acct(p.fp, p.nick)
		if problem := s.transfer(p.fp, jobEscrow, reward, "posting a job: "+what); problem != "" {
			s.tell(p, problem)
			return
		}
		j := &job{ID: b.Next, Text: what, Reward: reward, Poster: p.fp, PosterName: me, State: jobStateOpen,
			Cx: p.cx, Cz: p.cz, X: p.x, Y: p.y, Z: p.z, Posted: time.Now().Unix()}
		b.Next++
		b.Jobs = append(b.Jobs, j)
		s.saveJobs()
		p.lastJob = time.Now()
		s.tell(p, fmt.Sprintf("posted job #%d. %s is held by the board until you approve the work (/job pay %d) or cancel (/job cancel %d)", j.ID, s.money(reward), j.ID, j.ID))
		s.broadcast(chatMsg("*", fmt.Sprintf("%s posted a job for %s: %s   (/job %d)", me, s.money(reward), what, j.ID)))
		return
	}
	// everything else names a job: "/job 7" or "/job take 7"
	number := sub
	if len(f) > 2 {
		number = f[2]
	} else if _, err := strconv.Atoi(strings.TrimPrefix(sub, "#")); err == nil {
		sub = "show"
	} else {
		usage()
		return
	}
	j := s.jobByID(number)
	if j == nil {
		s.tell(p, "there is no job "+number+" (/jobs lists them)")
		return
	}
	isPoster, isWorker, boss := j.Poster == p.fp, j.Worker == p.fp, s.can(p, "money")
	switch sub {
	case "show":
		s.tell(p, s.jobLine(j))
		switch {
		case j.State == jobStateOpen && !isPoster:
			s.tell(p, fmt.Sprintf("  /job take %d to take it; /job go %d to go there", j.ID, j.ID))
		case isWorker && j.State == jobStateTaken:
			s.tell(p, fmt.Sprintf("  it is yours: /job done %d when finished, /job drop %d to give it up", j.ID, j.ID))
		case isWorker && j.State == jobStateDone:
			s.tell(p, "  waiting for "+j.PosterName+" to approve. If they say nothing for three days, you are paid anyway")
		case isPoster && j.State == jobStateDone:
			s.tell(p, fmt.Sprintf("  have a look, then /job pay %d to approve or /job reject %d to send it back", j.ID, j.ID))
		case isPoster:
			s.tell(p, fmt.Sprintf("  yours: /job cancel %d takes it down and returns the reward", j.ID))
		}
	case "go":
		if (!s.allowTP && !s.can(p, "*")) || !s.allowed(p, "tp") {
			s.tell(p, fmt.Sprintf("teleporting is not allowed here; the job is at chunk %d, %d", j.Cx, j.Cz))
			return
		}
		s.moveTo(p, j.Cx, j.Cz, j.X, j.Y, j.Z, 1)
	case "take":
		taken := 0
		for _, x := range b.Jobs {
			if x.Worker == p.fp {
				taken++
			}
		}
		switch {
		case j.State != jobStateOpen:
			s.tell(p, "that job is already taken by "+j.WorkerName)
		case isPoster:
			s.tell(p, "that is your own job")
		case taken >= jobMaxTaken:
			s.tell(p, fmt.Sprintf("you are already working on %d jobs; finish or drop one first", taken))
		default:
			j.Worker, j.WorkerName, j.State, j.Taken = p.fp, me, jobStateTaken, time.Now().Unix()
			s.saveJobs()
			s.tell(p, fmt.Sprintf("job #%d is yours: %s. It is at chunk %d, %d (/job go %d). When it is finished: /job done %d", j.ID, j.Text, j.Cx, j.Cz, j.ID, j.ID))
			s.note(j.Poster, fmt.Sprintf("%s took your job #%d (%s)", me, j.ID, j.Text))
		}
	case "drop":
		if !isWorker {
			s.tell(p, "you are not working on that job")
			return
		}
		j.Worker, j.WorkerName, j.State, j.Taken, j.Done = "", "", jobStateOpen, 0, 0
		s.saveJobs()
		s.tell(p, fmt.Sprintf("you gave up job #%d; it is open again", j.ID))
		s.note(j.Poster, fmt.Sprintf("%s gave up your job #%d (%s); it is open again", me, j.ID, j.Text))
	case "done", "finished":
		switch {
		case !isWorker:
			s.tell(p, "you are not working on that job")
		case j.State == jobStateDone:
			s.tell(p, "already reported; waiting for "+j.PosterName)
		default:
			j.State, j.Done, j.Claimed = jobStateDone, time.Now().Unix(), true
			s.saveJobs()
			s.tell(p, fmt.Sprintf("reported job #%d as finished. %s is asked to approve it; if they say nothing for three days you are paid anyway", j.ID, j.PosterName))
			s.note(j.Poster, fmt.Sprintf("%s says your job #%d (%s) is finished. Have a look (/job go %d), then /job pay %d to approve or /job reject %d to send it back", me, j.ID, j.Text, j.ID, j.ID, j.ID))
		}
	case "pay", "approve":
		switch {
		case !isPoster && !boss:
			s.tell(p, "only "+j.PosterName+" can approve that job")
		case j.Worker == "":
			s.tell(p, "nobody has taken that job yet")
		default:
			worker, reward := j.WorkerName, j.Reward
			if problem := s.payJob(j, ""); problem != "" {
				s.tell(p, problem)
				return
			}
			s.tell(p, fmt.Sprintf("job #%d approved: %s went to %s", j.ID, s.money(reward), worker))
			if !isPoster {
				s.note(j.Poster, fmt.Sprintf("an admin (%s) approved your job #%d: %s went to %s", me, j.ID, s.money(reward), worker))
			}
		}
	case "reject":
		switch {
		case !isPoster:
			s.tell(p, "only "+j.PosterName+" can send that job back")
		case j.State != jobStateDone:
			s.tell(p, "that job has not been reported finished")
		default:
			why := ""
			if len(f) > 3 {
				why = ": " + cleanText(strings.Join(f[3:], " "), 100, false)
			}
			j.State, j.Done = jobStateTaken, 0
			s.saveJobs()
			s.tell(p, fmt.Sprintf("sent job #%d back to %s", j.ID, j.WorkerName))
			s.note(j.Worker, fmt.Sprintf("%s is not happy with job #%d (%s) yet%s. Fix it and /job done %d again, or /job drop %d", j.PosterName, j.ID, j.Text, why, j.ID, j.ID))
		}
	case "cancel":
		switch {
		case !isPoster && !boss:
			s.tell(p, "only "+j.PosterName+" can cancel that job")
		case isPoster && !boss && j.Worker != "" && j.Claimed:
			// the work has been handed in at least once: the poster cannot walk off with it for nothing
			s.tell(p, fmt.Sprintf("%s has reported this job finished, so it cannot simply be cancelled: /job pay %d to approve, or /job reject %d to send it back. An admin can settle a disagreement", j.WorkerName, j.ID, j.ID))
		default:
			if j.Worker != "" {
				s.note(j.Worker, fmt.Sprintf("job #%d (%s) was cancelled by %s", j.ID, j.Text, me))
			}
			id, reward := j.ID, j.Reward
			s.refundJob(j, "was cancelled")
			if isPoster {
				s.tell(p, fmt.Sprintf("job #%d cancelled", id))
			} else {
				s.tell(p, fmt.Sprintf("job #%d cancelled; %s went back to its poster", id, s.money(reward)))
			}
		}
	default:
		usage()
	}
}
