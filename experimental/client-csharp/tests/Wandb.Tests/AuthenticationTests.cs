using System.Net;
using System.Net.Sockets;
using Google.Protobuf;
using Wandb.Internal;
using WandbInternal;

namespace Wandb.Tests;

public class AuthenticationTests
{
    [Theory]
    [InlineData(true)]
    [InlineData(false)]
    public async Task AuthenticateUsesAndCleansUpApiInstance(bool accepted)
    {
        using var listener = new TcpListener(IPAddress.Loopback, 0);
        listener.Start();
        var port = ((IPEndPoint)listener.LocalEndpoint).Port;
        using var client = new SocketInterface(new TcpConnectionProtocol(port), "unused");
        using var connection = await listener.AcceptTcpClientAsync();
        connection.ReceiveTimeout = 5000;
        using var stream = connection.GetStream();
        using var reader = new BinaryReader(stream);
        using var writer = new BinaryWriter(stream);

        ServerRequest ReadRequest()
        {
            Assert.Equal((byte)'W', reader.ReadByte());
            return ServerRequest.Parser.ParseFrom(reader.ReadBytes(reader.ReadInt32()));
        }

        void Respond(ServerResponse response)
        {
            writer.Write((byte)'W');
            writer.Write(response.CalculateSize());
            response.WriteTo(stream);
        }

        var login = client.Authenticate("test-key", "https://example.test/");
        var init = ReadRequest();
        Assert.NotEmpty(init.RequestId);
        Assert.Equal("wandb", init.ApiInitRequest.ServiceName);
        Assert.Equal("test-key", init.ApiInitRequest.Settings.ApiKey);
        Assert.Equal("https://example.test", init.ApiInitRequest.Settings.BaseUrl);
        Respond(new ServerResponse
        {
            RequestId = init.RequestId,
            ApiInitResponse = new ServerApiInitResponse { ApiId = "test-api" }
        });

        var auth = ReadRequest();
        Assert.NotEmpty(auth.RequestId);
        Assert.NotEqual(init.RequestId, auth.RequestId);
        Assert.Equal("test-api", auth.ApiRequest.ApiId);
        Assert.NotNull(auth.ApiRequest.AuthRequest.AuthenticateRequest);
        var response = new ApiResponse();
        if (accepted)
        {
            response.AuthResponse = new AuthResponse
            {
                AuthenticateResponse = new AuthenticateResponse { DefaultEntity = "team" }
            };
        }
        else
        {
            response.ApiErrorResponse = new ApiErrorResponse { Message = "invalid credentials" };
        }
        Respond(new ServerResponse { RequestId = auth.RequestId, ApiResponse = response });

        var cleanup = ReadRequest();
        Assert.Empty(cleanup.RequestId);
        Assert.Equal("test-api", cleanup.ApiCleanupRequest.ApiId);
        if (accepted)
        {
            Assert.Equal("team", await login);
        }
        else
        {
            var error = await Assert.ThrowsAsync<InvalidOperationException>(() => login);
            Assert.Equal("invalid credentials", error.Message);
        }
    }
}
