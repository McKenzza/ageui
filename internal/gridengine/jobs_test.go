package gridengine

import "testing"

func TestParseJobs(t *testing.T) {
	const xml = `<job_info><queue_info><Queue-List><name>batch.q@node.example.org</name>
 <job_list><JB_owner>alice</JB_owner><JB_job_number>7</JB_job_number>
 <JAT_task_number>3</JAT_task_number><state>r</state><JAT_start_time>2026-01-01T00:00:00Z</JAT_start_time>
 </job_list></Queue-List></queue_info><job_info>
 <job_list><JB_owner>alice</JB_owner><JB_job_number>7</JB_job_number>
 <state>hqw</state><tasks>5-9:2</tasks><JB_submission_time>1767225500000</JB_submission_time></job_list>
 </job_info></job_info>`
	for _, admin := range []bool{false, true} {
		jobs, err := ParseJobs([]byte(xml), admin)
		if err != nil || len(jobs["alice"]) != 2 {
			t.Fatalf("jobs=%v err=%v", jobs, err)
		}
		active, held := jobs["alice"][0], jobs["alice"][1]
		if active.Queue == nil || *active.Queue != "batch.q" || active.Node == nil || *active.Node != "node.example.org" || active.Tasks != "3" || active.StartedAt != 1767225600 || (active.ExecutionAction == "suspend-job") != admin {
			t.Errorf("active=%+v", active)
		}
		if !held.Waiting() || !held.OnHold || held.UserHold != nil || held.OperatorHold != nil || held.Tasks != "5-9:2" || held.SubmittedAt != 1767225500 {
			t.Errorf("held=%+v", held)
		}
	}
}

func TestRejectInvalidSnapshot(t *testing.T) {
	for _, xml := range []string{"<job_info>", "<job_info><queue_info><job_list/></queue_info></job_info>"} {
		if jobs, err := ParseJobs([]byte(xml), false); err == nil || jobs != nil {
			t.Fatalf("accepted %q", xml)
		}
	}
}
