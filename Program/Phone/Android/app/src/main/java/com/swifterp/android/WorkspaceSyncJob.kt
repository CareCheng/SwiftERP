package com.swifterp.android

import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch

internal fun scheduleWorkspaceSync(context: Context) {
    val scheduler = context.getSystemService(JobScheduler::class.java)
    val id = 2401
    if (scheduler.getPendingJob(id) != null) return
    scheduler.schedule(JobInfo.Builder(id, ComponentName(context, WorkspaceSyncJob::class.java))
        .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
        .setBackoffCriteria(30_000, JobInfo.BACKOFF_POLICY_EXPONENTIAL)
        .setPersisted(true)
        .build())
}

class WorkspaceSyncJob : JobService() {
    private val scope = CoroutineScope(Dispatchers.Main.immediate)
    private var active: Job? = null

    override fun onStartJob(params: JobParameters): Boolean {
        active = scope.launch {
            val retry = try {
                SwiftApi.shared(applicationContext).backgroundSync()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                true
            }
            jobFinished(params, retry)
        }
        return true
    }

    override fun onStopJob(params: JobParameters): Boolean {
        active?.cancel()
        return true
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }
}
