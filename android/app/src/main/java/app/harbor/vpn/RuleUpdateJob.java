package app.harbor.vpn;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;
import org.json.JSONObject;

// The Go timer handles an open app / active tunnel. JobScheduler also gives
// Android an opportunity to check when the app process has been reclaimed.
public final class RuleUpdateJob extends JobService {
  private static final int ID = 17591;
  private volatile boolean stopped;

  static void schedule(Context context) {
    try {
      JSONObject s = new JSONObject(Engine.rules("rulesState", "", ""));
      JobScheduler jobs = context.getSystemService(JobScheduler.class);
      if (!s.optBoolean("auto") || s.optInt("sources") == 0) {
        jobs.cancel(ID);
      } else if (jobs.getPendingJob(ID) == null) {
        jobs.schedule(
            new JobInfo.Builder(ID, new ComponentName(context, RuleUpdateJob.class))
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .setPeriodic(15 * 60 * 1000L)
                .setPersisted(true)
                .build());
      }
    } catch (Exception ignored) {
      /* In-app checks remain active. */
    }
  }

  @Override
  public boolean onStartJob(JobParameters params) {
    stopped = false;
    new Thread(
            () -> {
              if (Engine.openRules(this).isEmpty()) Engine.rules("rulesDue", "", "");
              if (!stopped) jobFinished(params, false);
            },
            "Harbor rule updates")
        .start();
    return true;
  }

  @Override
  public boolean onStopJob(JobParameters params) {
    stopped = true;
    return true;
  }
}
