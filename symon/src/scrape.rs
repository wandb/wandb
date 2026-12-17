//! OpenMetrics and DCGM exporter endpoints, scraped over HTTP.
//!
//! One scrape per sweep serves every subscriber that asked for an endpoint,
//! and the label sets of a metric are numbered once per endpoint, so every
//! subscriber sees the same `openmetrics.<endpoint>.<metric>.<index>` keys.

use std::collections::{BTreeMap, HashMap, HashSet};
use std::sync::Mutex;
use std::time::Duration;

use log::{debug, warn};
use regex_lite::Regex;
use reqwest::{Client, IntoUrl, Url, redirect::Policy};
use serde::Deserialize;

use crate::metrics::{self, Filter, Sample, Scope};
use crate::monitors::Collector;
use crate::wandb_internal::{
    AcceleratorMetrics, AcceleratorType, EnvironmentRecord, GenericMetric, GetMetadataRequest,
    GpuNvidiaInfo, MetricLabel, NvidiaMetrics, SystemMetricsSample, accelerator_metrics::Vendor,
    metric_info::Kind,
};

const TIMEOUT: Duration = Duration::from_secs(5);

// Allow room for text and filtered-out metrics before the Go client's
// 4 MiB gRPC receive limit. A DCGM endpoint shares this across its queries.
const MAX_SCRAPE_BYTES: usize = 16 * 1024 * 1024;

type Headers = BTreeMap<String, String>;
type LabelSet = BTreeMap<String, String>;

/// An OpenMetrics endpoint as a subscriber configured it.
#[derive(Clone, PartialEq, Eq, Hash)]
struct Endpoint {
    name: String,
    url: String,
    headers: Headers,
    filters: Vec<Filter>,
}

/// A metric regex and the label regexes that must all match.
type CompiledFilter = (Regex, Vec<(String, Regex)>);

/// What the scrapes of an endpoint share: its compiled filters and the
/// index of every label set seen so far, by metric.
struct EndpointState {
    /// A filter that does not compile is kept as None and never matches,
    /// as in wandb-core, so a typo does not let every metric through.
    filters: Vec<Option<CompiledFilter>>,
    indexes: HashMap<String, HashMap<LabelSet, usize>>,
    /// Budget for new series identities. Never recycle an existing index.
    series_bytes_left: usize,
}

impl EndpointState {
    fn new(filters: &[Filter]) -> Self {
        let compile = |filter: &Filter| {
            let metric = Regex::new(&filter.metric_regex)?;
            let labels = filter
                .label_regexes
                .iter()
                .map(|(label, regex)| Ok((label.clone(), Regex::new(regex)?)))
                .collect::<Result<Vec<_>, regex_lite::Error>>()?;
            Ok::<_, regex_lite::Error>((metric, labels))
        };
        let filters = filters
            .iter()
            .map(|filter| {
                compile(filter)
                    .map_err(|e| warn!("OpenMetrics filter {filter:?} matches nothing: {e}"))
                    .ok()
            })
            .collect();
        Self {
            filters,
            indexes: HashMap::new(),
            series_bytes_left: MAX_SCRAPE_BYTES,
        }
    }

    /// Whether a sample passes the filters: any filter whose metric regex
    /// matches `<name>.<metric>` and whose label regexes all match.
    fn keep(&self, name: &str, metric: &str, labels: &HashMap<String, String>) -> bool {
        if self.filters.is_empty() {
            return true;
        }
        let full_name = format!("{name}.{metric}");
        self.filters
            .iter()
            .flatten()
            .any(|(metric_regex, label_regexes)| {
                metric_regex.is_match(&full_name)
                    && label_regexes.iter().all(|(label, regex)| {
                        labels.get(label).is_some_and(|value| regex.is_match(value))
                    })
            })
    }

    /// Keep existing series available even when an exporter continually
    /// introduces new labels. Charge for the strings and their descriptors,
    /// without trying to measure the allocator or map overhead.
    fn series(&mut self, metric: &str, labels: &LabelSet) -> Option<usize> {
        if let Some(&index) = self.indexes.get(metric).and_then(|m| m.get(labels)) {
            return Some(index);
        }
        if self.series_bytes_left == 0 {
            return None;
        }
        let bytes = size_of::<LabelSet>()
            + metric.len()
            + labels
                .iter()
                .map(|(k, v)| size_of::<(String, String)>() + k.len() + v.len())
                .sum::<usize>();
        if bytes > self.series_bytes_left {
            warn!("OpenMetrics series limit reached, ignoring new series");
            self.series_bytes_left = 0;
            return None;
        }
        self.series_bytes_left -= bytes;
        let indexes = self.indexes.entry(metric.to_owned()).or_default();
        let index = indexes.len();
        indexes.insert(labels.clone(), index);
        Some(index)
    }

    /// The gauges and counters in one scrape of endpoint `name`. Each label
    /// set of a metric is numbered in the order it was first seen.
    fn metrics(&mut self, name: &str, text: &str) -> Vec<GenericMetric> {
        let mut metrics = Vec::new();
        for (metric, labels, kind, value) in parse(text) {
            if !self.keep(name, &metric, &labels) {
                continue;
            }
            let labels: LabelSet = labels.into_iter().collect();
            let Some(series) = self.series(&metric, &labels) else {
                continue;
            };
            metrics.push(GenericMetric {
                source: name.to_string(),
                name: metric,
                labels: labels
                    .into_iter()
                    .map(|(key, value)| MetricLabel { key, value })
                    .collect(),
                kind: kind as i32,
                value: Some(value),
                series: series as u32,
            });
        }
        metrics
    }
}

/// The gauge and counter samples of a Prometheus text exposition, as
/// (metric, labels, kind, value). Samples of other or unknown types are
/// skipped.
fn parse(text: &str) -> Vec<(String, HashMap<String, String>, Kind, f64)> {
    let mut types: HashMap<&str, &str> = HashMap::new();
    let mut samples = Vec::new();
    for line in text.lines() {
        let line = line.trim();
        if let Some(rest) = line.strip_prefix("# TYPE ") {
            if let Some((metric, kind)) = rest.trim().split_once(char::is_whitespace) {
                types.insert(metric, kind.trim());
            }
            continue;
        }
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        let Some((metric, labels, rest)) = split_sample(line) else {
            continue;
        };
        let kind = match types.get(metric) {
            Some(&"gauge") => Kind::Gauge,
            Some(&"counter") => Kind::Counter,
            _ => continue,
        };
        let Some(Ok(value)) = rest.split_whitespace().next().map(str::parse::<f64>) else {
            continue;
        };
        samples.push((metric.to_string(), labels, kind, value));
    }
    samples
}

/// Splits `metric{labels} value [timestamp]` into its parts.
fn split_sample(line: &str) -> Option<(&str, HashMap<String, String>, &str)> {
    match line.find('{') {
        Some(open) => {
            let close = line.rfind('}')?;
            let labels = parse_labels(line.get(open + 1..close)?)?;
            Some((&line[..open], labels, &line[close + 1..]))
        }
        None => {
            let (metric, rest) = line.split_once(char::is_whitespace)?;
            Some((metric, HashMap::new(), rest))
        }
    }
}

/// Parses `name="value",...`, where a value may contain commas and the
/// escapes `\"`, `\\` and `\n`.
fn parse_labels(text: &str) -> Option<HashMap<String, String>> {
    let mut labels = HashMap::new();
    let mut rest = text.trim_start_matches([',', ' ']);
    while !rest.is_empty() {
        let (name, after) = rest.split_once('=')?;
        let quoted = after.strip_prefix('"')?;
        let mut chars = quoted.char_indices();
        let mut value = String::new();
        let end = loop {
            match chars.next()? {
                (i, '"') => break i,
                (_, '\\') => value.push(match chars.next()?.1 {
                    'n' => '\n',
                    c => c,
                }),
                (_, c) => value.push(c),
            }
        };
        labels.insert(name.trim().to_string(), value);
        rest = quoted[end + 1..].trim_start_matches([',', ' ']);
    }
    Some(labels)
}

/// The base URL and PromQL queries of a Prometheus instant-query URL such
/// as `http://gateway:9400/api/v1/query?query=DCGM_FI_DEV_GPU_TEMP`.
fn parse_promql_url(url: &str) -> Result<(String, Vec<String>), String> {
    let url = Url::parse(url).map_err(|e| e.to_string())?;
    let host = url.host_str().ok_or("no host")?;
    let base = match url.port() {
        Some(port) => format!("{}://{host}:{port}", url.scheme()),
        None => format!("{}://{host}", url.scheme()),
    };
    let queries: Vec<String> = url
        .query_pairs()
        .filter(|(key, _)| key == "query")
        .map(|(_, query)| query.into_owned())
        .collect();
    if queries.is_empty() {
        return Err("no query parameter provided".to_string());
    }
    Ok((base, queries))
}

#[derive(Deserialize)]
struct PromResponse {
    status: String,
    #[serde(default)]
    data: PromData,
    #[serde(default, rename = "errorType")]
    error_type: String,
    #[serde(default)]
    error: String,
}

#[derive(Deserialize, Default)]
struct PromData {
    #[serde(default, rename = "resultType")]
    result_type: String,
    #[serde(default)]
    result: Vec<PromSample>,
}

/// One element of an instant query's vector: its labels and the sample's
/// timestamp and value, the value encoded as a string.
#[derive(Deserialize)]
struct PromSample {
    metric: BTreeMap<String, String>,
    value: (f64, String),
}

/// A DCGM exporter sample about one GPU.
struct GpuSample {
    name: String,
    value: f64,
    index: String,
    uuid: String,
    model_name: String,
    /// The node, or else the hostname, the GPU is in.
    label: String,
}

impl GpuSample {
    /// Parses a sample, or None without a GPU index or a numeric value.
    fn parse(sample: PromSample) -> Option<Self> {
        let get = |label: &str| sample.metric.get(label).cloned().unwrap_or_default();
        let device = get("device");
        let mut index = get("gpu");
        if index.is_empty() {
            index = device.strip_prefix("nvidia").unwrap_or(&device).to_string();
        }
        if index.is_empty() {
            return None;
        }
        let node = get("node");
        Some(Self {
            name: get("__name__"),
            value: sample.value.1.parse().ok()?,
            index,
            uuid: get("uuid"),
            model_name: get("modelName"),
            label: if node.is_empty() {
                get("hostname")
            } else {
                node
            },
        })
    }

    /// Sets the field this sample measures on its GPU in `devices`, in the
    /// field's unit. Samples of other fields and of GPUs without a numeric
    /// index are dropped.
    fn apply(&self, devices: &mut Vec<AcceleratorMetrics>) {
        const MIB: f64 = 1024.0 * 1024.0;
        let Ok(index) = self.index.parse() else {
            return;
        };
        let position = devices
            .iter()
            .position(|device| device.index == index && device.host == self.label);
        let device = match position {
            Some(position) => &mut devices[position],
            None => {
                devices.push(AcceleratorMetrics {
                    r#type: AcceleratorType::NvidiaGpu as i32,
                    index,
                    uuid: self.uuid.clone(),
                    host: self.label.clone(),
                    source: "dcgm-exporter".to_string(),
                    model: self.model_name.clone(),
                    vendor: Some(Vendor::Nvidia(NvidiaMetrics::default())),
                    ..Default::default()
                });
                devices.last_mut().expect("just pushed")
            }
        };
        let value = self.value;
        // Framebuffer sizes are in MiB and the utilizations in percent.
        let bytes = (value * MIB) as u64;
        let ratio = value / 100.0;
        match self.name.as_str() {
            "DCGM_FI_DEV_GPU_TEMP" => device.temperature_c = Some(value),
            "DCGM_FI_DEV_POWER_USAGE" => device.power_w = Some(value),
            "DCGM_FI_DEV_GPU_UTIL" => device.utilization_ratio = Some(ratio),
            "DCGM_FI_DEV_MEM_COPY_UTIL" => device.memory_activity_ratio = Some(ratio),
            "DCGM_FI_DEV_FB_USED" => device.memory_used_bytes = Some(bytes),
            "DCGM_FI_DEV_FB_TOTAL" => device.memory_total_bytes = Some(bytes),
            "DCGM_FI_DEV_TOTAL_ENERGY_CONSUMPTION" => device.energy_j = Some(value / 1000.0),
            _ => {}
        }
        let Some(Vendor::Nvidia(nvidia)) = &mut device.vendor else {
            return;
        };
        match self.name.as_str() {
            "DCGM_FI_DEV_SM_CLOCK" => nvidia.sm_clock_hz = Some(value * 1e6),
            "DCGM_FI_DEV_FB_FREE" => nvidia.memory_free_bytes = Some(bytes),
            "DCGM_FI_PROF_PCIE_TX_BYTES" => nvidia.pcie_tx_bytes_per_s = Some(value),
            "DCGM_FI_PROF_PCIE_RX_BYTES" => nvidia.pcie_rx_bytes_per_s = Some(value),
            "DCGM_FI_PROF_NVLINK_TX_BYTES" => nvidia.nvlink_tx_bytes_per_s = Some(value),
            "DCGM_FI_PROF_NVLINK_RX_BYTES" => nvidia.nvlink_rx_bytes_per_s = Some(value),
            "DCGM_FI_DEV_MEMORY_TEMP" => nvidia.memory_temperature_c = Some(value),
            "DCGM_FI_DEV_GPU_MAX_OP_TEMP" => nvidia.max_operating_temperature_c = Some(value),
            "DCGM_FI_DEV_MEM_MAX_OP_TEMP" => {
                nvidia.memory_max_operating_temperature_c = Some(value)
            }
            "DCGM_FI_PROF_SM_ACTIVE" => nvidia.sm_active_ratio = Some(value),
            "DCGM_FI_PROF_SM_OCCUPANCY" => nvidia.sm_occupancy_ratio = Some(value),
            "DCGM_FI_PROF_PIPE_TENSOR_ACTIVE" => nvidia.pipe_tensor_active_ratio = Some(value),
            "DCGM_FI_PROF_PIPE_FP64_ACTIVE" => nvidia.pipe_fp64_active_ratio = Some(value),
            "DCGM_FI_PROF_PIPE_FP32_ACTIVE" => nvidia.pipe_fp32_active_ratio = Some(value),
            "DCGM_FI_PROF_PIPE_FP16_ACTIVE" => nvidia.pipe_fp16_active_ratio = Some(value),
            _ => {}
        }
    }
}

/// The URL without credentials, query or fragment, for logging.
fn redact(url: &str) -> String {
    let Ok(mut url) = Url::parse(url) else {
        return "<invalid URL>".to_string();
    };
    let _ = url.set_username("");
    let _ = url.set_password(None);
    url.set_query(None);
    url.set_fragment(None);
    url.to_string()
}

async fn request(
    client: &Client,
    url: impl IntoUrl,
    headers: &Headers,
    limit: usize,
) -> Result<Vec<u8>, String> {
    let mut request = client.get(url);
    for (name, value) in headers {
        request = request.header(name.as_str(), value.as_str());
    }
    let redact_error = |e: reqwest::Error| e.without_url().to_string();
    let mut response = request
        .send()
        .await
        .and_then(reqwest::Response::error_for_status)
        .map_err(redact_error)?;
    // Count the bytes actually received, including for chunked responses.
    let mut body = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(redact_error)? {
        if chunk.len() > limit - body.len() {
            return Err("scrape exceeded the response size limit".into());
        }
        body.extend_from_slice(&chunk);
    }
    Ok(body)
}

/// The GPU samples of every query of a DCGM exporter URL.
async fn query_dcgm(
    client: &Client,
    exporter: &str,
    headers: &Headers,
) -> Result<Vec<GpuSample>, String> {
    let (base, queries) = parse_promql_url(exporter)?;
    let mut samples = Vec::new();
    let mut remaining = MAX_SCRAPE_BYTES;
    for query in queries {
        let url = Url::parse_with_params(&format!("{base}/api/v1/query"), [("query", &query)])
            .map_err(|e| e.to_string())?;
        let body = request(client, url, headers, remaining).await?;
        remaining -= body.len();
        let response: PromResponse = serde_json::from_slice(&body).map_err(|e| {
            format!(
                "invalid Prometheus response at line {}, column {}",
                e.line(),
                e.column()
            )
        })?;
        if response.status != "success" {
            return Err(format!("{}: {}", response.error_type, response.error));
        }
        if response.data.result_type != "vector" {
            return Err(format!(
                "unexpected result type {:?}",
                response.data.result_type
            ));
        }
        samples.extend(
            response
                .data
                .result
                .into_iter()
                .filter_map(GpuSample::parse),
        );
    }
    Ok(samples)
}

/// Groups the scopes by the endpoints `of` reads from them, in order of
/// first appearance.
fn group_by<K: PartialEq>(
    scopes: &[Scope],
    of: impl Fn(&Scope) -> Vec<K>,
) -> Vec<(K, Vec<&Scope>)> {
    let mut groups: Vec<(K, Vec<&Scope>)> = Vec::new();
    for scope in scopes {
        for key in of(scope) {
            match groups.iter_mut().find(|(k, _)| *k == key) {
                Some((_, scopes)) => scopes.push(scope),
                None => groups.push((key, vec![scope])),
            }
        }
    }
    groups
}

pub struct Scraper {
    client: Client,
    same_origin_client: Client,
    /// The state of every endpoint ever asked for; a handful per process.
    endpoints: Mutex<HashMap<Endpoint, EndpointState>>,
    /// The URLs whose last request failed, each logged once.
    failing: Mutex<HashSet<String>>,
}

impl Scraper {
    pub fn new() -> Option<Self> {
        let build = |policy| {
            Client::builder()
                .timeout(TIMEOUT)
                .redirect(policy)
                .build()
                .map_err(|e| warn!("HTTP scraping disabled: {e}"))
                .ok()
        };
        // reqwest strips Authorization on cross-origin redirects, but custom
        // headers such as X-API-Key would reach the new origin.
        let same_origin = Policy::custom(|attempt| {
            if attempt
                .previous()
                .first()
                .is_some_and(|url| url.origin() == attempt.url().origin())
            {
                Policy::default().redirect(attempt)
            } else {
                attempt.error("cross-origin redirect with custom scrape headers")
            }
        });
        Some(Self {
            client: build(Policy::default())?,
            same_origin_client: build(same_origin)?,
            endpoints: Mutex::new(HashMap::new()),
            failing: Mutex::new(HashSet::new()),
        })
    }

    fn client_for(&self, headers: &Headers) -> &Client {
        if headers.is_empty() {
            &self.client
        } else {
            &self.same_origin_client
        }
    }

    /// Unwraps a request's result, logging a failure once until the URL
    /// is read successfully again.
    fn check<T>(&self, url: &str, result: Result<T, String>) -> Option<T> {
        let mut failing = self.failing.lock().unwrap_or_else(|e| e.into_inner());
        match result {
            Ok(value) => {
                failing.remove(url);
                Some(value)
            }
            Err(e) => {
                let shown = redact(url);
                if failing.insert(url.to_string()) {
                    warn!("Failed to scrape {shown}: {e}");
                } else {
                    debug!("Failed to scrape {shown}: {e}");
                }
                None
            }
        }
    }
}

#[async_trait::async_trait]
impl Collector for Scraper {
    async fn collect_metrics(
        &self,
        scopes: &[Scope],
    ) -> Result<Sample, Box<dyn std::error::Error>> {
        let endpoints = group_by(scopes, |scope| {
            scope
                .open_metrics_endpoints
                .iter()
                .map(|(name, url)| Endpoint {
                    name: name.clone(),
                    url: url.clone(),
                    headers: scope.open_metrics_http_headers.clone(),
                    filters: scope.open_metrics_filters.clone(),
                })
                .collect()
        });
        let exporters = group_by(scopes, |scope| {
            if scope.dcgm_exporter.is_empty() {
                Vec::new()
            } else {
                vec![(
                    scope.dcgm_exporter.clone(),
                    scope.open_metrics_http_headers.clone(),
                )]
            }
        });
        if endpoints.is_empty() && exporters.is_empty() {
            return Ok(Sample::default());
        }

        // One attempt per sweep; the next sweep retries.
        let scrapes: Vec<_> = endpoints
            .iter()
            .map(|(endpoint, _)| {
                let client = self.client_for(&endpoint.headers).clone();
                let url = endpoint.url.clone();
                let headers = endpoint.headers.clone();
                tokio::spawn(
                    async move { request(&client, &url, &headers, MAX_SCRAPE_BYTES).await },
                )
            })
            .collect();
        let queries: Vec<_> = exporters
            .iter()
            .map(|((exporter, headers), _)| {
                let client = self.client_for(headers).clone();
                let exporter = exporter.clone();
                let headers = headers.clone();
                // Every subscriber waits for this sweep. All queries to one
                // exporter share the same timeout.
                tokio::spawn(async move {
                    tokio::time::timeout(TIMEOUT, query_dcgm(&client, &exporter, &headers))
                        .await
                        .map_err(|_| "DCGM exporter timed out")?
                })
            })
            .collect();

        let mut sample = Sample::default();
        for scope in scopes {
            sample.scoped.entry(scope.clone()).or_default();
        }

        let mut scraped = Vec::with_capacity(scrapes.len());
        for scrape in scrapes {
            scraped.push(scrape.await.unwrap_or_else(|e| Err(e.to_string())));
        }
        let mut queried = Vec::with_capacity(queries.len());
        for query in queries {
            queried.push(query.await.unwrap_or_else(|e| Err(e.to_string())));
        }

        // The label indexes outlive a paused run, as they did in wandb-core.
        let mut states = self.endpoints.lock().unwrap_or_else(|e| e.into_inner());
        for ((endpoint, scopes), result) in endpoints.iter().zip(scraped) {
            let Some(text) = self.check(&endpoint.url, result) else {
                continue;
            };
            let state = states
                .entry(endpoint.clone())
                .or_insert_with(|| EndpointState::new(&endpoint.filters));
            let generic = state.metrics(&endpoint.name, &String::from_utf8_lossy(&text));
            for scope in scopes {
                let record = &mut sample.scoped.get_mut(scope).unwrap().record;
                record.generic.extend(generic.iter().cloned());
            }
        }
        for (((exporter, _), scopes), result) in exporters.iter().zip(queried) {
            let Some(samples) = self.check(exporter, result) else {
                continue;
            };
            let mut devices = Vec::new();
            for gpu in &samples {
                gpu.apply(&mut devices);
            }
            let record = SystemMetricsSample {
                accelerators: devices,
                ..Default::default()
            };
            for scope in scopes {
                metrics::merge(&mut sample.scoped.get_mut(scope).unwrap().record, &record);
            }
        }
        Ok(sample)
    }

    async fn collect_metadata(
        &self,
        _samples: &HashMap<String, &metrics::MetricValue>,
    ) -> EnvironmentRecord {
        EnvironmentRecord::default()
    }

    /// Lists the GPUs a DCGM exporter reports a model name and UUID for.
    async fn probe(&self, request: &GetMetadataRequest, metadata: &mut EnvironmentRecord) {
        if request.dcgm_exporter.is_empty() {
            return;
        }
        let headers = request
            .open_metrics_http_headers
            .iter()
            .map(|(name, value)| (name.clone(), value.clone()))
            .collect();
        let result = query_dcgm(self.client_for(&headers), &request.dcgm_exporter, &headers).await;
        if let Some(samples) = self.check(&request.dcgm_exporter, result) {
            record_dcgm_gpus(metadata, &samples);
        }
    }
}

/// A GPU can appear in several queries. Keep the first complete entry for each UUID.
fn record_dcgm_gpus(metadata: &mut EnvironmentRecord, samples: &[GpuSample]) {
    let mut seen = HashSet::new();
    let gpus: Vec<GpuNvidiaInfo> = samples
        .iter()
        .filter(|sample| !sample.model_name.is_empty() && !sample.uuid.is_empty())
        .filter(|sample| seen.insert(&sample.uuid))
        .map(|sample| GpuNvidiaInfo {
            name: sample.model_name.clone(),
            uuid: sample.uuid.clone(),
            ..Default::default()
        })
        .collect();
    if let Some(first) = gpus.first() {
        metadata.gpu_count = gpus.len() as u32;
        metadata.gpu_type = first.name.clone();
        metadata.gpu_nvidia.extend(gpus);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const TEXT: &str = "\
# TYPE DCGM_FI_DEV_GPU_TEMP gauge
DCGM_FI_DEV_GPU_TEMP{gpu=\"0\",pod=\"wandb-1\"} 40
DCGM_FI_DEV_GPU_TEMP{gpu=\"1\",pod=\"other\"} 41
# TYPE requests_total counter
requests_total 7
untyped_metric 3
";

    fn filter(metric_regex: &str, label_regexes: &[(&str, &str)]) -> Filter {
        Filter {
            metric_regex: metric_regex.to_string(),
            label_regexes: label_regexes
                .iter()
                .map(|(label, regex)| (label.to_string(), regex.to_string()))
                .collect(),
        }
    }

    /// The metric's key in the legacy form, `openmetrics.<source>.<name>.<series>`.
    fn key(metric: &GenericMetric) -> String {
        format!(
            "openmetrics.{}.{}.{}",
            metric.source, metric.name, metric.series
        )
    }

    fn keys(filters: &[Filter]) -> Vec<String> {
        EndpointState::new(filters)
            .metrics("node1", TEXT)
            .iter()
            .map(key)
            .collect()
    }

    #[test]
    fn filters_keep_the_samples_any_filter_matches() {
        let temp0 = "openmetrics.node1.DCGM_FI_DEV_GPU_TEMP.0";
        let temp1 = "openmetrics.node1.DCGM_FI_DEV_GPU_TEMP.1";
        let requests = "openmetrics.node1.requests_total.0";

        // No filters keeps every gauge and counter.
        assert_eq!(keys(&[]), [temp0, temp1, requests]);
        // A sequence-style filter matches "<endpoint>.<metric>".
        assert_eq!(keys(&[filter("node[0-9].requests", &[])]), [requests]);
        assert_eq!(keys(&[filter("node[2-9].requests", &[])]), [""; 0]);
        // A mapping-style filter also needs every label regex to match.
        assert_eq!(keys(&[filter(".*TEMP", &[("pod", "^wandb-")])]), [temp0]);
        assert_eq!(
            keys(&[
                filter(".*TEMP", &[("pod", "^wandb-")]),
                filter(".*TEMP", &[("gpu", "1")])
            ]),
            [temp0, temp1]
        );
        // A label the sample lacks fails the filter.
        assert_eq!(keys(&[filter(".*", &[("pod", ".*")])]), [temp0, temp1]);
        // A filter that does not compile matches nothing.
        assert_eq!(keys(&[filter("(", &[])]), [""; 0]);
    }

    #[test]
    fn label_sets_keep_their_index_across_scrapes() {
        let mut state = EndpointState::new(&[]);
        let first = state.metrics("n", "# TYPE m gauge\nm{a=\"1\"} 1\nm{a=\"2\"} 2\n");
        let second = state.metrics(
            "n",
            "# TYPE m gauge\nm{a=\"2\"} 5\nm{a=\"3\"} 6\nm{a=\"1\"} 4\n",
        );
        let keys = |metrics: &[GenericMetric]| {
            metrics
                .iter()
                .map(|metric| format!("{}={}", key(metric), metric.value.unwrap()))
                .collect::<Vec<_>>()
        };
        assert_eq!(keys(&first), ["openmetrics.n.m.0=1", "openmetrics.n.m.1=2"]);
        assert_eq!(
            keys(&second),
            [
                "openmetrics.n.m.1=5",
                "openmetrics.n.m.2=6",
                "openmetrics.n.m.0=4"
            ]
        );
    }

    #[test]
    fn a_full_index_preserves_existing_series_and_ignores_new_names() {
        let mut state = EndpointState::new(&[]);
        state.metrics("n", "# TYPE m gauge\nm{a=\"1\"} 1\nm{a=\"2\"} 2\n");
        state.series_bytes_left = 1;
        let readings = state.metrics(
            "n",
            "# TYPE other gauge\nother 1\n# TYPE m gauge\nm{a=\"3\"} 3\nm{a=\"2\"} 4\n",
        );
        assert_eq!(readings.len(), 1);
        assert_eq!(key(&readings[0]), "openmetrics.n.m.1");
        assert_eq!(state.indexes.len(), 1);
    }

    #[test]
    fn label_values_may_contain_commas_and_escaped_quotes() {
        let labels = parse_labels(r#"a="x,y", b="say \"hi\"""#).unwrap();
        assert_eq!(labels["a"], "x,y");
        assert_eq!(labels["b"], "say \"hi\"");
    }

    #[tokio::test]
    async fn scrape_headers_stay_on_the_original_origin() {
        use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
        use tokio::net::TcpListener;

        let _ = rustls::crypto::ring::default_provider().install_default();
        let scraper = Scraper::new().unwrap();
        let source = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let target = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let url = format!("http://{}/start", source.local_addr().unwrap());
        let other = format!("http://{}/metrics", target.local_addr().unwrap());
        let scopes = [Scope {
            open_metrics_endpoints: [("node".into(), url)].into(),
            open_metrics_http_headers: [("x-api-key".into(), "secret".into())].into(),
            ..Default::default()
        }];

        let redirects = async {
            for location in ["/next", &other] {
                let (mut socket, _) = source.accept().await.unwrap();
                let mut request = String::new();
                let mut reader = BufReader::new(&mut socket);
                while !request.ends_with("\r\n\r\n") {
                    assert_ne!(reader.read_line(&mut request).await.unwrap(), 0);
                }
                assert!(request.contains("x-api-key: secret"));
                let response = format!(
                    "HTTP/1.1 302 Found\r\nLocation: {location}\r\nConnection: close\r\n\r\n"
                );
                socket.write_all(response.as_bytes()).await.unwrap();
            }
        };
        let scrape = scraper.collect_metrics(&scopes);
        tokio::select! {
            _ = target.accept() => panic!("followed a cross-origin redirect"),
            (_, result) = async { tokio::join!(redirects, scrape) } => { result.unwrap(); }
            _ = tokio::time::sleep(TIMEOUT) => panic!("did not follow the same-origin redirect"),
        }
    }

    #[test]
    fn redact_drops_credentials_and_query() {
        assert_eq!(
            redact("https://user:secret@host:9400/metrics?token=secret#x"),
            "https://host:9400/metrics"
        );
        assert_eq!(redact("not a url secret"), "<invalid URL>");
    }

    #[test]
    fn dcgm_metadata_counts_each_gpu_once_across_queries() {
        let sample = |name: &str, uuid: &str| GpuSample {
            name: name.into(),
            uuid: uuid.into(),
            model_name: "H100".into(),
            index: "0".into(),
            label: String::new(),
            value: 50.0,
        };
        let samples = [
            sample("DCGM_FI_DEV_GPU_TEMP", "GPU-a"),
            sample("DCGM_FI_DEV_GPU_TEMP", "GPU-b"),
            sample("DCGM_FI_DEV_POWER_USAGE", "GPU-a"),
        ];
        let mut metadata = EnvironmentRecord::default();
        record_dcgm_gpus(&mut metadata, &samples);
        assert_eq!(metadata.gpu_count, 2);
        let ids: Vec<_> = metadata
            .gpu_nvidia
            .iter()
            .map(|gpu| gpu.uuid.as_str())
            .collect();
        assert_eq!(ids, ["GPU-a", "GPU-b"]);
    }

    #[test]
    fn promql_url_splits_into_base_and_queries() {
        assert_eq!(
            parse_promql_url(
                "http://localhost:9090/api/v1/query?query=q1&query=q2{node=\"l1337\"}"
            )
            .unwrap(),
            (
                "http://localhost:9090".to_string(),
                vec!["q1".to_string(), "q2{node=\"l1337\"}".to_string()]
            )
        );
        assert_eq!(
            parse_promql_url("https://gateway/api/v1/query?query=q")
                .unwrap()
                .0,
            "https://gateway"
        );
        assert!(parse_promql_url("http://localhost:9090/metrics").is_err());
        assert!(parse_promql_url("://invalid-url").is_err());
    }
}
