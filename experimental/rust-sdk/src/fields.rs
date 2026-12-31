use crate::Value;

/// Named values for [history](crate::Run::log), [config](crate::Run::update_config)
/// or [summary](crate::Run::update_summary).
///
/// Pass a pair, an array of pairs or a JSON object directly. For names computed
/// at runtime, collect an iterator of pairs into `Fields`.
///
/// ```no_run
/// # fn log_scores(run: &wandb::Run) -> wandb::Result<()> {
/// let scores = [0.91, 0.84];
/// let row: wandb::Fields = scores.into_iter().enumerate()
///     .map(|(i, score)| (format!("fold/{i}"), score))
///     .collect();
/// run.log(row)
/// # }
/// ```
#[derive(Clone, Debug)]
pub struct Fields(pub(crate) Value);

impl From<Value> for Fields {
    fn from(value: Value) -> Self {
        Self(value)
    }
}

impl<K: Into<String>, V: Into<Value>> From<(K, V)> for Fields {
    fn from(pair: (K, V)) -> Self {
        Self::from([pair])
    }
}

impl<K: Into<String>, V: Into<Value>, const N: usize> From<[(K, V); N]> for Fields {
    fn from(pairs: [(K, V); N]) -> Self {
        pairs.into_iter().collect()
    }
}

impl<K: Into<String>, V: Into<Value>> FromIterator<(K, V)> for Fields {
    fn from_iter<T: IntoIterator<Item = (K, V)>>(iter: T) -> Self {
        Self(iter.into_iter().collect())
    }
}

/// Logs one history row with [`Run::log`](crate::Run::log) and returns its result.
///
/// Use local variable names as keys or assign expressions to named fields.
/// Quote keys containing punctuation. Each field can have a different type.
/// Values are passed by value. Use `label = label.as_str()` to keep an owned
/// string available for the next step.
///
/// ```no_run
/// # fn train(run: &wandb::Run) -> wandb::Result<()> {
/// let epoch = 3;
/// let loss = 0.42;
/// wandb::log!(run, epoch, loss, "val/accuracy" = 0.95)?;
/// # Ok(())
/// # }
/// ```
#[macro_export]
macro_rules! log {
    (@pair $key:ident) => {
        (stringify!($key), $crate::Value::from($key))
    };
    (@pair $key:ident = $value:expr) => {
        (stringify!($key), $crate::Value::from($value))
    };
    (@pair $key:literal = $value:expr) => {
        ($key, $crate::Value::from($value))
    };
    ($run:expr, $($key:tt $(= $value:expr)?),+ $(,)?) => {
        ($run).log([$($crate::log!(@pair $key $(= $value)?)),+])
    };
}
