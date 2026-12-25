//! A single W&B run.

use std::fmt;
use std::path::PathBuf;
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use crate::Fields;
use crate::connection::Connection;
use crate::error::{Error, Result};
use crate::session::SessionInner;
use crate::settings::{RunSettings, Settings};
use crate::wandb_internal as pb;

pub(crate) const INIT_TIMEOUT: Duration = Duration::from_secs(90);
// Give core time to report its own timeout before cancelling the request.
const RESPONSE_GRACE: Duration = Duration::from_secs(10);
// Allow a dropped run to persist its exit without waiting for long uploads.
const DROP_TIMEOUT: Duration = Duration::from_secs(2);
const SUMMARY_TIMEOUT: Duration = Duration::from_secs(30);
pub(crate) const FINISH_TIMEOUT: Duration = Duration::from_secs(600);

/// An active W&B run.
///
/// Created with [`crate::init`] or [`crate::Session::init_run`]. Call
/// [`Run::finish`] to flush and upload all data at the end of the run.
///
/// Dropping an unfinished run attempts to close it with a nonzero exit code.
/// An explicit `finish` waits for core to confirm completion.
#[must_use = "call Run::finish to flush the run"]
pub struct Run {
    settings: RunSettings,
    connection: Connection,
    // Keep core alive until our connection has closed.
    session: Arc<SessionInner>,
    finished: bool,
}

impl fmt::Debug for Run {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Run")
            .field("id", &self.id())
            .field("name", &self.name())
            .finish_non_exhaustive()
    }
}

impl Run {
    /// The unique ID of the run.
    #[must_use]
    pub fn id(&self) -> &str {
        &self.settings.run_id
    }

    /// The display name of the run.
    #[must_use]
    pub fn name(&self) -> &str {
        &self.settings.run_name
    }

    /// The project selected for the run.
    #[must_use]
    pub fn project(&self) -> &str {
        &self.settings.project
    }

    /// The user or team that owns the run, if known.
    #[must_use]
    pub fn entity(&self) -> Option<&str> {
        (!self.settings.entity.is_empty()).then_some(&self.settings.entity)
    }

    /// The URL of the run in the W&B UI, or `None` in offline mode.
    #[must_use]
    pub fn url(&self) -> Option<String> {
        if self.settings.offline() {
            None
        } else {
            Some(self.settings.run_url())
        }
    }

    /// Directory containing the run's transaction log, files and logs.
    #[must_use]
    pub fn sync_dir(&self) -> PathBuf {
        self.settings.sync_dir()
    }

    /// Declares the run to wandb-core and waits for it to be created.
    pub(crate) fn init(session: Arc<SessionInner>, options: Settings) -> Result<Self> {
        let settings = RunSettings::resolve(&options)?;
        let config = options.config.map(config_record).transpose()?;
        let connection = Connection::connect(&session.process.transport)?;
        let settings_proto = settings.to_proto()?;
        settings.create_dirs()?;

        // Create the stream that owns this run in wandb-core.
        let request_id = crate::generate_id(12);
        connection.request(
            &pb::ServerRequest {
                request_id,
                server_request_type: Some(pb::server_request::ServerRequestType::InformInit(
                    pb::ServerInformInitRequest {
                        settings: Some(settings_proto),
                        info: Some(pb::RecordInfo {
                            stream_id: settings.run_id.clone(),
                            ..Default::default()
                        }),
                    },
                )),
            },
            INIT_TIMEOUT,
        )?;

        // Only an acknowledged stream belongs to us. From here on, Drop
        // also cleans up if the initial run upsert fails.
        let mut run = Self {
            settings,
            connection,
            session,
            finished: false,
        };
        run.start(config)?;
        tracing::info!(run_id = run.id(), "started W&B run");
        Ok(run)
    }

    /// Creates the run upstream and starts its upload machinery.
    fn start(&mut self, config: Option<pb::ConfigRecord>) -> Result<()> {
        // Mark the start of the transaction log.
        self.publish(pb::record::RecordType::Header(pb::HeaderRecord::default()))?;

        // Create the run upstream (or locally in offline mode) and adopt the
        // server-assigned attributes.
        let result = self.deliver(
            pb::record::RecordType::Run(pb::RunRecord {
                run_id: self.settings.run_id.clone(),
                entity: self.settings.entity.clone(),
                project: self.settings.project.clone(),
                display_name: self.settings.run_name.clone(),
                tags: self.settings.run_tags.clone(),
                config,
                start_time: Some(self.settings.start_time.into()),
                info: Some(self.record_info()),
                ..Default::default()
            }),
            INIT_TIMEOUT + RESPONSE_GRACE,
        )?;
        match result.result_type {
            Some(pb::result::ResultType::RunResult(update)) => {
                if let Some(error) = update.error {
                    return Err(Error::Server(error.message));
                }
                let upserted = update
                    .run
                    .ok_or(Error::UnexpectedResponse("missing run in run result"))?;
                self.settings.entity = upserted.entity;
                self.settings.project = upserted.project;
                self.settings.run_name = upserted.display_name;
            }
            _ => return Err(Error::UnexpectedResponse("expected a run result")),
        }

        Ok(())
    }

    /// Logs metrics to the run's history.
    ///
    /// Pass a pair, an array of pairs, [`Fields`] or a JSON object. For mixed
    /// types and variable shorthand use [`crate::log!`]. Each call records one
    /// row. The SDK adds a Unix timestamp in seconds unless you set `_timestamp`.
    ///
    /// # Examples
    ///
    /// ```no_run
    /// # fn main() -> wandb::Result<()> {
    /// # let run = wandb::init(Default::default())?;
    /// run.log(("loss", 0.42))?;
    /// run.log([("loss", 0.35), ("accuracy", 0.9)])?;
    /// # run.finish()
    /// # }
    /// ```
    ///
    /// # Errors
    /// Returns an error for non-object input or if the write to core fails.
    pub fn log(&self, data: impl Into<Fields>) -> Result<()> {
        let mut data = object(data.into().0)?;
        if !data.contains_key("_timestamp") {
            let time = SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map_err(|_| Error::InvalidInput("clock precedes the Unix epoch".into()))?;
            data.insert("_timestamp".into(), time.as_secs_f64().into());
        }
        let item = to_items(data)
            .map(|(key, value_json)| pb::HistoryItem {
                key,
                value_json,
                ..Default::default()
            })
            .collect();
        self.publish(request_record(pb::request::RequestType::PartialHistory(
            pb::PartialHistoryRequest {
                item,
                ..Default::default()
            },
        )))
    }

    /// Updates keys in the run's config using the same inputs as [`Self::log`].
    ///
    /// # Errors
    /// Returns an error for non-object input or if the write to core fails.
    pub fn update_config(&self, config: impl Into<Fields>) -> Result<()> {
        let record = config_record(config.into().0)?;
        self.publish(pb::record::RecordType::Config(record))
    }

    /// Updates keys in the run's summary.
    ///
    /// Accepts the same inputs as [`Self::log`]. Logging to history also
    /// updates the summary with the latest value of each metric.
    ///
    /// # Errors
    /// Returns an error for non-object input or if the write to core fails.
    pub fn update_summary(&self, summary: impl Into<Fields>) -> Result<()> {
        let update = to_items(object(summary.into().0)?)
            .map(|(key, value_json)| pb::SummaryItem {
                key,
                value_json,
                ..Default::default()
            })
            .collect();
        self.publish(pb::record::RecordType::Summary(pb::SummaryRecord {
            update,
            ..Default::default()
        }))
    }

    /// Returns the run's current summary as a JSON object.
    ///
    /// # Errors
    /// Returns an error if core cannot provide a valid JSON summary.
    pub fn summary(&self) -> Result<serde_json::Value> {
        decode_summary(self.get_summary_items()?)
    }

    /// Requests a flush and marks the run successful.
    ///
    /// This waits for core to finish. Individual server-side upload failures
    /// can still appear only in `logs/debug-internal.log` under [`Self::sync_dir`].
    ///
    /// # Errors
    /// Returns an error if core fails to confirm completion or times out.
    /// In that case some data may not have reached the server.
    pub fn finish(self) -> Result<()> {
        self.finish_with_exit_code(0)
    }

    /// Asks core to flush and finish with a caller-supplied exit code.
    ///
    /// Use zero for success and a nonzero code for failure. This has the
    /// same completion guarantees as [`Self::finish`].
    ///
    /// # Errors
    /// Returns an error on timeout, loss of connection or an unexpected response.
    pub fn finish_with_exit_code(mut self, exit_code: i32) -> Result<()> {
        self.close(exit_code, FINISH_TIMEOUT + RESPONSE_GRACE)
    }

    fn close(&mut self, exit_code: i32, timeout: Duration) -> Result<()> {
        // Even if the response is lost, never enqueue a second exit.
        self.finished = true;
        let result = self.deliver(exit_record(exit_code), timeout);
        // Core processes requests in order on each socket. After acknowledging
        // Exit, it must remove this stream before the session sends Teardown.
        // Keep both notifications on the control connection. If Exit timed
        // out, keep Finish behind it on the original stream instead.
        let connection = if result.is_ok() {
            &self.session.connection
        } else {
            &self.connection
        };
        let close = connection.notify(&pb::ServerRequest {
            server_request_type: Some(pb::server_request::ServerRequestType::InformFinish(
                pb::ServerInformFinishRequest {
                    info: Some(self.record_info()),
                },
            )),
            ..Default::default()
        });
        check_exit(&result?)?;
        close
    }

    fn get_summary_items(&self) -> Result<Vec<pb::SummaryItem>> {
        let result = self.deliver(
            request_record(pb::request::RequestType::GetSummary(
                pb::GetSummaryRequest { info: None },
            )),
            SUMMARY_TIMEOUT,
        )?;
        match response_of(result)? {
            pb::response::ResponseType::GetSummaryResponse(r) => Ok(r.item),
            _ => Err(Error::UnexpectedResponse("expected a summary response")),
        }
    }

    fn record_info(&self) -> pb::RecordInfo {
        pb::RecordInfo {
            stream_id: self.settings.run_id.clone(),
            ..Default::default()
        }
    }

    /// Sends a record for this run without waiting for a response.
    fn publish(&self, record_type: pb::record::RecordType) -> Result<()> {
        self.connection.notify(&pb::ServerRequest {
            server_request_type: Some(pb::server_request::ServerRequestType::RecordPublish(
                self.record(record_type),
            )),
            ..Default::default()
        })
    }

    /// Sends a record for this run and waits for its result.
    fn deliver(
        &self,
        record_type: pb::record::RecordType,
        timeout: Duration,
    ) -> Result<pb::Result> {
        let request_id = crate::generate_id(12);
        let mut record = self.record(record_type);
        record.control = Some(pb::Control {
            mailbox_slot: request_id.clone(),
            req_resp: true,
            ..Default::default()
        });

        let response = self.connection.request(
            &pb::ServerRequest {
                request_id,
                server_request_type: Some(pb::server_request::ServerRequestType::RecordPublish(
                    record,
                )),
            },
            timeout,
        )?;
        match response.server_response_type {
            Some(pb::server_response::ServerResponseType::ResultCommunicate(result)) => Ok(result),
            _ => Err(Error::UnexpectedResponse("expected a record result")),
        }
    }

    fn record(&self, record_type: pb::record::RecordType) -> pb::Record {
        pb::Record {
            record_type: Some(record_type),
            info: Some(self.record_info()),
            ..Default::default()
        }
    }
}

impl Drop for Run {
    fn drop(&mut self) {
        if !self.finished {
            // InformFinish closes core's work queue. Sending it immediately
            // after a fire-and-forget Exit can discard the exit itself.
            if let Err(error) = self.close(1, DROP_TIMEOUT) {
                tracing::warn!(%error, run_id = self.id(), "could not finish abandoned run");
            }
        }
    }
}

fn config_record(config: serde_json::Value) -> Result<pb::ConfigRecord> {
    let update = to_items(object(config)?)
        .map(|(key, value_json)| pb::ConfigItem {
            key,
            value_json,
            ..Default::default()
        })
        .collect();
    Ok(pb::ConfigRecord {
        update,
        ..Default::default()
    })
}

fn exit_record(exit_code: i32) -> pb::record::RecordType {
    pb::record::RecordType::Exit(pb::RunExitRecord {
        exit_code,
        ..Default::default()
    })
}

fn check_exit(result: &pb::Result) -> Result<()> {
    match &result.result_type {
        Some(pb::result::ResultType::ExitResult(exit)) if exit.timed_out => {
            Err(Error::Timeout(FINISH_TIMEOUT))
        }
        Some(pb::result::ResultType::ExitResult(_)) => Ok(()),
        _ => Err(Error::UnexpectedResponse("expected an exit result")),
    }
}

fn decode_summary(items: Vec<pb::SummaryItem>) -> Result<serde_json::Value> {
    let mut summary = serde_json::Map::new();
    for item in items {
        let value = serde_json::from_str(&item.value_json)
            .map_err(|_| Error::UnexpectedResponse("invalid JSON in summary"))?;
        let (leaf, path) = item.nested_key.split_last().unwrap_or((&item.key, &[]));
        let mut node = &mut summary;
        for part in path {
            node = node
                .entry(part.clone())
                .or_insert_with(|| serde_json::Value::Object(serde_json::Map::new()))
                .as_object_mut()
                .ok_or(Error::UnexpectedResponse(
                    "summary key is both a value and an object",
                ))?;
        }
        if node.insert(leaf.clone(), value).is_some() {
            return Err(Error::UnexpectedResponse("duplicate summary key"));
        }
    }
    Ok(serde_json::Value::Object(summary))
}

/// Wraps a request in a record, as required by the wandb protocol.
fn request_record(request_type: pb::request::RequestType) -> pb::record::RecordType {
    pb::record::RecordType::Request(pb::Request {
        request_type: Some(request_type),
    })
}

/// Unwraps the response carried by a record result.
fn response_of(result: pb::Result) -> Result<pb::response::ResponseType> {
    match result.result_type {
        Some(pb::result::ResultType::Response(pb::Response {
            response_type: Some(response_type),
        })) => Ok(response_type),
        _ => Err(Error::UnexpectedResponse("expected a request response")),
    }
}

type Object = serde_json::Map<String, serde_json::Value>;

fn object(data: serde_json::Value) -> Result<Object> {
    match data {
        serde_json::Value::Object(map) => Ok(map),
        _ => Err(Error::InvalidInput("expected a JSON object".into())),
    }
}

fn to_items(data: Object) -> impl Iterator<Item = (String, String)> {
    data.into_iter()
        .map(|(key, value)| (key, value.to_string()))
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn invalid_input_does_not_echo_its_contents() {
        let error = object(json!("secret")).unwrap_err();
        assert!(!error.to_string().contains("secret"));
    }

    #[test]
    fn summary_decodes_both_key_formats() {
        let items = vec![
            pb::SummaryItem {
                key: "epoch".into(),
                value_json: "3".into(),
                ..Default::default()
            },
            pb::SummaryItem {
                nested_key: vec!["eval".into(), "loss".into()],
                value_json: "0.5".into(),
                ..Default::default()
            },
        ];
        assert_eq!(
            decode_summary(items).unwrap(),
            json!({"epoch": 3, "eval": {"loss": 0.5}})
        );
    }

    #[test]
    fn malformed_summary_is_not_silently_dropped() {
        let item = pb::SummaryItem {
            key: "x".into(),
            value_json: "{".into(),
            ..Default::default()
        };
        assert!(matches!(
            decode_summary(vec![item]),
            Err(Error::UnexpectedResponse(_))
        ));
    }

    #[test]
    fn finish_requires_confirmation() {
        assert!(matches!(
            check_exit(&pb::Result::default()),
            Err(Error::UnexpectedResponse(_))
        ));
        let timeout = pb::Result {
            result_type: Some(pb::result::ResultType::ExitResult(pb::RunExitResult {
                timed_out: true,
            })),
            ..Default::default()
        };
        assert!(matches!(check_exit(&timeout), Err(Error::Timeout(_))));
    }
}
