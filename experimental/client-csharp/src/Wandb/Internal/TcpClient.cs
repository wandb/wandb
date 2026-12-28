using System.Collections.Concurrent;
using System.Net.Sockets;
using Google.Protobuf;

namespace Wandb.Internal
{
    using WandbInternal;

    /// <summary>
    /// Provides functionality to communicate with the Wandb server over TCP.
    /// </summary>
    public class WandbTcpClient : IAsyncDisposable
    {
        private NetworkStream? _networkStream;
        private readonly CancellationTokenSource _cancellationTokenSource;
        private Task? _receiveTask;
        private readonly ConcurrentDictionary<string, TaskCompletionSource<ServerResponse>> _pendingRequests;
        private readonly SemaphoreSlim _writeSemaphore = new(1, 1);

        /// <summary>
        /// Initializes a new instance using an existing socket.
        /// </summary>
        /// <param name="networkStream">The connected socket.</param>
        public WandbTcpClient(Socket socket)
        {
            ArgumentNullException.ThrowIfNull(socket);

            _networkStream = new NetworkStream(socket, ownsSocket: true);
            _cancellationTokenSource = new CancellationTokenSource();
            _pendingRequests = new ConcurrentDictionary<string, TaskCompletionSource<ServerResponse>>();
            _receiveTask = Task.Run(() => ReceiveLoopAsync(_cancellationTokenSource.Token));
        }

        /// <summary>
        /// Sends a <see cref="ServerRequest"/> message asynchronously and optionally waits for a response.
        /// </summary>
        /// <param name="message">The message to send.</param>
        /// <param name="timeoutMilliseconds">
        /// The timeout in milliseconds to wait for a response. If zero or less, does not wait for a response.
        /// </param>
        /// <returns>
        /// A task representing the asynchronous operation. The task result contains the <see cref="ServerResponse"/>
        /// if a response is received within the timeout period; otherwise, <c>null</c>.
        /// </returns>
        /// <exception cref="ArgumentNullException">Thrown when the <paramref name="message"/> is <c>null</c>.</exception>
        /// <exception cref="InvalidOperationException">Thrown on connection or server errors.</exception>
        /// <exception cref="TimeoutException">Thrown when the response is not received within the timeout period.</exception>
        public async Task<ServerResponse?> SendAsync(ServerRequest message, int timeoutMilliseconds = 0)
        {
            ArgumentNullException.ThrowIfNull(message);

            var packet = Pack(message.ToByteArray());
            if (timeoutMilliseconds <= 0)
            {
                await WriteAsync(packet).ConfigureAwait(false);
                return null;
            }

            var requestId = message.RequestId;
            var tcs = new TaskCompletionSource<ServerResponse>(TaskCreationOptions.RunContinuationsAsynchronously);
            if (string.IsNullOrEmpty(requestId) || !_pendingRequests.TryAdd(requestId, tcs))
            {
                throw new InvalidOperationException("A unique request ID is required when waiting for a response.");
            }

            try
            {
                await WriteAsync(packet).ConfigureAwait(false);
                var response = await tcs.Task.WaitAsync(TimeSpan.FromMilliseconds(timeoutMilliseconds))
                    .ConfigureAwait(false);
                if (response.ErrorResponse is { } error)
                {
                    throw new InvalidOperationException(error.Message);
                }
                return response;
            }
            finally
            {
                _pendingRequests.TryRemove(requestId, out _);
            }
        }

        private async Task WriteAsync(byte[] packet)
        {
            if (_networkStream == null)
            {
                throw new InvalidOperationException("Not connected.");
            }

            // Wait for the semaphore before writing
            await _writeSemaphore.WaitAsync().ConfigureAwait(false);
            try
            {
                await _networkStream.WriteAsync(packet).ConfigureAwait(false);
            }
            catch (IOException ex)
            {
                throw new InvalidOperationException("Failed to write to the network stream.", ex);
            }
            finally
            {
                _writeSemaphore.Release();
            }
        }

        /// <summary>
        /// Continuously reads messages from the network stream until cancellation is requested.
        /// </summary>
        /// <param name="cancellationToken">A token to monitor for cancellation requests.</param>
        /// <returns>A task that represents the asynchronous receive loop operation.</returns>
        private async Task ReceiveLoopAsync(CancellationToken cancellationToken)
        {
            try
            {
                while (!cancellationToken.IsCancellationRequested)
                {
                    var message = await ReadMessageAsync(cancellationToken).ConfigureAwait(false);
                    if (message == null)
                    {
                        break;
                    }
                    ProcessReceivedMessage(message);
                }
            }
            catch (OperationCanceledException) when (cancellationToken.IsCancellationRequested)
            {
                // Disposing the client stops the receive loop.
            }
            catch (Exception ex)
            {
                Console.WriteLine($"Receive loop exception: {ex.Message}");
            }
        }

        /// <summary>
        /// Reads a single <see cref="ServerResponse"/> message from the network stream.
        /// </summary>
        /// <param name="cancellationToken">A token to monitor for cancellation requests.</param>
        /// <returns>
        /// A task representing the asynchronous read operation. The task result contains the <see cref="ServerResponse"/>
        /// read from the stream, or <c>null</c> if the connection is closed.
        /// </returns>
        /// <exception cref="InvalidOperationException">Thrown when the client is not connected.</exception>
        /// <exception cref="InvalidDataException">Thrown when the message format is invalid.</exception>
        private async Task<ServerResponse?> ReadMessageAsync(CancellationToken cancellationToken)
        {
            byte[] header = new byte[5];
            int bytesRead = 0;
            while (bytesRead < 5)
            {
                if (_networkStream == null)
                {
                    throw new InvalidOperationException("Not connected.");
                }
                int read = await _networkStream.ReadAsync(header.AsMemory(bytesRead, 5 - bytesRead), cancellationToken).ConfigureAwait(false);
                if (read == 0)
                {
                    // Connection closed
                    return null;
                }
                bytesRead += read;
            }

            if (header[0] != (byte)'W')
            {
                throw new InvalidDataException("Invalid message format.");
            }

            uint length = BitConverter.ToUInt32(header, 1);

            byte[] data = new byte[length];
            bytesRead = 0;
            while (bytesRead < length)
            {
                if (_networkStream == null)
                {
                    throw new InvalidOperationException("Not connected.");
                }
                int read = await _networkStream.ReadAsync(data.AsMemory(bytesRead, (int)length - bytesRead), cancellationToken).ConfigureAwait(false);
                if (read == 0)
                {
                    // Connection closed
                    return null;
                }
                bytesRead += read;
            }

            var message = ServerResponse.Parser.ParseFrom(data);
            return message;
        }

        /// <summary>
        /// Processes a received <see cref="ServerResponse"/> message by completing the corresponding request task.
        /// </summary>
        /// <param name="message">The message to process.</param>
        private void ProcessReceivedMessage(ServerResponse message)
        {
            // A response can arrive after the request timed out and was cancelled.
            if (_pendingRequests.TryGetValue(message.RequestId, out var tcs))
            {
                tcs.TrySetResult(message);
            }
        }

        /// <summary>
        /// Packs raw data into the protocol format by adding a header.
        /// </summary>
        /// <param name="data">The data to pack.</param>
        /// <returns>The packed data with the protocol header.</returns>
        private static byte[] Pack(byte[] data)
        {
            // Packet format: header + data
            byte[] packet = new byte[1 + 4 + data.Length];
            // Header format: "W" (1 byte) + data length (4 bytes)
            packet[0] = (byte)'W';
            byte[] lengthBytes = BitConverter.GetBytes((uint)data.Length);
            Array.Copy(lengthBytes, 0, packet, 1, 4);
            Array.Copy(data, 0, packet, 5, data.Length);
            return packet;
        }

        /// <summary>
        /// Releases all resources used by the <see cref="WandbTcpClient"/>.
        /// </summary>
        public async ValueTask DisposeAsync()
        {
            await _cancellationTokenSource.CancelAsync().ConfigureAwait(false);
            if (_receiveTask != null)
            {
                await _receiveTask.ConfigureAwait(false);
            }
            _cancellationTokenSource.Dispose();
            _networkStream?.Close();
            _writeSemaphore.Dispose();
        }
    }
}
