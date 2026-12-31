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

    /// Verifies the configured credentials and returns the user's default entity.
    ///
    /// This optional check uses the same credentials as [run creation](Self::init_run).
    /// Core can refresh a cached browser or identity token during verification.
    /// Future runs still resolve their own credentials.
    ///
    /// # Errors
    /// Returns an error in offline mode, without credentials or if the server
    /// cannot verify the credentials.
    pub fn authenticate(&self, settings: &Settings) -> Result<String> {
        use pb::server_request::ServerRequestType;
        use pb::server_response::ServerResponseType;

        if settings.mode()? == Mode::Offline {
            return Err(Error::InvalidInput(
                "cannot authenticate in offline mode".into(),
            ));
        }
        let connection = &self.inner.connection;
        let request = |kind| {
            connection.request(
                &pb::ServerRequest {
                    request_id: crate::generate_id(12),
                    server_request_type: Some(kind),
                },
                AUTHENTICATE_TIMEOUT,
            )
        };
        let init = request(ServerRequestType::ApiInitRequest(
            pb::ServerApiInitRequest {
                settings: Some(settings.auth_proto()?),
                service_name: "wandb-rust".into(),
            },
        ))?;
        let Some(ServerResponseType::ApiInitResponse(init)) = init.server_response_type else {
            return Err(Error::UnexpectedResponse(
                "expected API initialization response",
            ));
        };
        if !init.error_message.is_empty() || init.api_id.is_empty() {
            return Err(Error::Server("failed to initialize authentication".into()));
        }

        let auth = pb::AuthRequest {
            request: Some(pb::auth_request::Request::AuthenticateRequest(
                pb::AuthenticateRequest {},
            )),
        };
        let result = request(ServerRequestType::ApiRequest(pb::ApiRequest {
            api_id: init.api_id.clone(),
            request: Some(pb::api_request::Request::AuthRequest(auth)),
        }));
        // Release the API instance even on timeouts or rejected credentials.
        let cleanup = connection.notify(&pb::ServerRequest {
            server_request_type: Some(ServerRequestType::ApiCleanupRequest(
                pb::ServerApiCleanupRequest {
                    api_id: init.api_id,
                },
            )),
            ..Default::default()
        });
        let Some(ServerResponseType::ApiResponse(response)) = result?.server_response_type else {
            return Err(Error::UnexpectedResponse("expected API response"));
        };
        match response.response {
            Some(pb::api_response::Response::AuthResponse(pb::AuthResponse {
                response: Some(pb::auth_response::Response::AuthenticateResponse(viewer)),
            })) => {
                cleanup?;
                Ok(viewer.default_entity)
            }
            Some(pb::api_response::Response::ApiErrorResponse(error)) => {
                // Server-provided error messages can include credentials.
                let message = if error.http_status > 0 {
                    format!("authentication failed (HTTP {})", error.http_status)
                } else {
                    "authentication failed".into()
                };
                Err(Error::Server(message))
            }
            _ => Err(Error::UnexpectedResponse(
                "expected authentication response",
            )),
        }
    }
}

/// Shared session state, kept alive by the session and each of its runs.
#[derive(Debug)]
pub(crate) struct SessionInner {
    pub connection: Connection,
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
