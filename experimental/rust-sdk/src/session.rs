//! A session owns a wandb-core service process and the connection to it.

use std::sync::Arc;
use std::time::Duration;

use crate::connection::Connection;
use crate::error::{Error, Result};
use crate::launcher::CoreProcess;
use crate::run::Run;
use crate::settings::{Mode, Settings};
use crate::wandb_internal as pb;

const AUTHENTICATE_TIMEOUT: Duration = Duration::from_secs(30);

// Successful runs have already been flushed by the time the last owner exits.
const TEARDOWN_TIMEOUT: Duration = Duration::from_secs(10);

/// One local `wandb-core` process shared by several runs.
///
/// Each run has independent settings and a separate connection, so closing
/// one stream cannot block requests for another. The process shuts down
/// when the last session handle and all its runs have been dropped.
#[derive(Clone, Debug)]
pub struct Session {
    inner: Arc<SessionInner>,
}

impl Session {
    /// Starts `wandb-core` and opens its control connection.
    ///
    /// # Errors
    /// Returns an error if the executable cannot start or connect.
    pub fn new() -> Result<Self> {
        let process = CoreProcess::launch()?;
        let connection = Connection::connect(&process.transport)?;
        Ok(Self {
            inner: Arc::new(SessionInner {
                connection,
                process,
            }),
        })
    }

    /// Starts a run. Leave the run ID unset to get a fresh ID on each call.
    ///
    /// # Errors
    /// Returns an error for invalid settings, a local I/O failure or
    /// if core cannot create the run.
    pub fn init_run(&self, settings: Settings) -> Result<Run> {
        Run::init(Arc::clone(&self.inner), settings)
    }

    /// Verifies an API key and returns the server's default entity.
    ///
    /// This optional check does not change the session or authenticate future
    /// runs. Identity federation authenticates during [run creation](Self::init_run).
    ///
    /// # Errors
    /// Returns an error in offline mode, when using identity federation,
    /// without an API key or if the server cannot verify the key.
    pub fn authenticate(&self, settings: &Settings) -> Result<String> {
        if settings.mode()? == Mode::Offline {
            return Err(Error::InvalidInput(
                "cannot authenticate in offline mode".into(),
            ));
        }
        if settings.identity_token_file().is_some() {
            return Err(Error::InvalidInput(
                "identity federation authenticates at init_run, skip the API key check".into(),
            ));
        }
        let base_url = settings.base_url()?;
        let api_key = settings.api_key_for(&base_url)?.ok_or_else(|| {
            Error::InvalidInput("no API key configured, set WANDB_API_KEY".into())
        })?;

        // wandb-core responds to authenticate requests without a request_id,
        // echoing `_info` instead; send the request ID as the stream ID too.
        let request_id = crate::generate_id(12);
        let request = pb::ServerRequest {
            request_id: request_id.clone(),
            server_request_type: Some(pb::server_request::ServerRequestType::Authenticate(
                pb::ServerAuthenticateRequest {
                    api_key,
                    base_url,
                    info: Some(pb::RecordInfo {
                        stream_id: request_id,
                        ..Default::default()
                    }),
                },
            )),
        };
        let response = self
            .inner
            .connection
            .request(&request, AUTHENTICATE_TIMEOUT)?;

        match response.server_response_type {
            Some(pb::server_response::ServerResponseType::AuthenticateResponse(auth)) => {
                if auth.error_status.is_empty() {
                    Ok(auth.default_entity)
                } else {
                    Err(Error::Server(auth.error_status))
                }
            }
            _ => Err(Error::UnexpectedResponse("expected authenticate response")),
        }
    }
}

/// Shared session state, kept alive by the session and each of its runs.
#[derive(Debug)]
pub(crate) struct SessionInner {
    connection: Connection,
    pub process: CoreProcess,
}

impl Drop for SessionInner {
    fn drop(&mut self) {
        // Ask wandb-core to flush all runs and exit, then wait for it.
        let sent = self.connection.notify(&pb::ServerRequest {
            server_request_type: Some(pb::server_request::ServerRequestType::InformTeardown(
                pb::ServerInformTeardownRequest {
                    exit_code: 1,
                    info: None,
                },
            )),
            ..Default::default()
        });
        self.connection.close();
        if sent.is_ok()
            && let Err(e) = self.process.join(TEARDOWN_TIMEOUT)
        {
            tracing::warn!("failed to shut down wandb-core: {e}");
        }
    }
}
