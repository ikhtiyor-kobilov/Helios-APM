package playbook

import "testing"

// The failure scenario table: what each runtime, driver and database really
// writes when a thing breaks, and the kind of failure SIRIUS must read in it.
//
// This measures one layer, the recognition of a recorded failure. That a whole
// incident is traced to its component is internal/investigate's scenarios.
// The last block is the false-positive half: text that carries a word of some
// kind and is not that kind. A new needle in adviceRules is tried against all
// of it.
var failureMessages = []struct{ runtime, exception, message, want string }{
	// TLS: the peer was reached, and its certificate or protocol was refused.
	{"go", "*url.Error", `Get "https://pay.example": tls: failed to verify certificate: x509: certificate has expired or is not yet valid`, AdviceTLSFailed},
	{"go", "", "x509: certificate signed by unknown authority", AdviceTLSFailed},
	{"go", "", "remote error: tls: handshake failure", AdviceTLSFailed},
	{"python", "ssl.SSLCertVerificationError", "[SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed: certificate has expired (_ssl.c:1007)", AdviceTLSFailed},
	{"java", "javax.net.ssl.SSLHandshakeException", "PKIX path building failed: sun.security.provider.certpath.SunCertPathBuilderException: unable to find valid certification path to requested target", AdviceTLSFailed},
	{"java", "javax.net.ssl.SSLPeerUnverifiedException", "Certificate for <pay.example> doesn't match any of the subject alternative names: [example.org]", AdviceTLSFailed},
	{"node", "Error", "unable to verify the first certificate", AdviceTLSFailed},
	{"node", "CERT_HAS_EXPIRED", "certificate has expired", AdviceTLSFailed},
	{"node", "Error", "self-signed certificate in certificate chain", AdviceTLSFailed},
	{"dotnet", "System.Security.Authentication.AuthenticationException", "The remote certificate is invalid according to the validation procedure: RemoteCertificateNameMismatch", AdviceTLSFailed},
	{"php", "GuzzleHttp\\Exception\\RequestException", "cURL error 60: SSL certificate problem: unable to get local issuer certificate", AdviceTLSFailed},
	{"ruby", "OpenSSL::SSL::SSLError", "SSL_connect returned=1 errno=0 state=error: certificate verify failed (certificate has expired)", AdviceTLSFailed},

	// A name that did not resolve, and a peer that was not there.
	{"go", "", "dial tcp: lookup orders on 127.0.0.11:53: no such host", AdviceConnectionRefused},
	{"java", "java.net.UnknownHostException", "orders", AdviceConnectionRefused},
	{"python", "socket.gaierror", "[Errno -2] Name or service not known", AdviceConnectionRefused},
	{"node", "Error", "getaddrinfo EAI_AGAIN orders", AdviceConnectionRefused},
	{"dotnet", "System.Net.Http.HttpRequestException", "No such host is known. (orders:80)", AdviceConnectionRefused},
	{"php", "ErrorException", "php_network_getaddresses: getaddrinfo failed: Name or service not known", AdviceConnectionRefused},
	{"rust", "", "error trying to connect: dns error: failed to lookup address information: Name does not resolve", AdviceConnectionRefused},
	{"elixir", "Mint.TransportError", "non-existing domain (nxdomain)", AdviceConnectionRefused},
	{"go", "", "dial tcp 10.0.0.4:5432: connect: connection refused", AdviceConnectionRefused},
	{"java", "java.net.ConnectException", "Connection refused", AdviceConnectionRefused},
	{"java", "java.net.NoRouteToHostException", "No route to host", AdviceConnectionRefused},
	{"python", "ConnectionRefusedError", "[Errno 111] Connection refused", AdviceConnectionRefused},
	{"node", "Error", "read ECONNRESET", AdviceConnectionRefused},
	{"dotnet", "System.Net.Sockets.SocketException", "Connection refused", AdviceConnectionRefused},
	{"ruby", "Errno::ECONNREFUSED", `Failed to open TCP connection to orders:80 (Connection refused - connect(2) for "orders" port 80)`, AdviceConnectionRefused},
	{"node", "TypeError", "fetch failed", AdviceRequestFailed},

	// Timeouts.
	{"go", "", "context deadline exceeded (Client.Timeout exceeded while awaiting headers)", AdviceTimeout},
	{"java", "java.net.SocketTimeoutException", "Read timed out", AdviceTimeout},
	{"python", "asyncio.exceptions.TimeoutError", "", AdviceTimeout},
	{"node", "AxiosError", "timeout of 5000ms exceeded", AdviceTimeout},
	{"dotnet", "System.TimeoutException", "The operation has timed out.", AdviceTimeout},
	{"grpc", "", "4 DEADLINE_EXCEEDED: Deadline exceeded", AdviceTimeout},
	{"postgresql", "org.postgresql.util.PSQLException", "ERROR: canceling statement due to statement timeout", AdviceTimeout},

	// Waiting for a lock, which is not a slow dependency.
	{"mysql", "com.mysql.cj.jdbc.exceptions.MySQLTransactionRollbackException", "Lock wait timeout exceeded; try restarting transaction", AdviceLockTimeout},
	{"postgresql", "psycopg.errors.LockNotAvailable", "canceling statement due to lock timeout", AdviceLockTimeout},
	{"postgresql", "", `could not obtain lock on row in relation "orders"`, AdviceLockTimeout},
	{"sqlserver", "Microsoft.Data.SqlClient.SqlException", "Lock request time out period exceeded.", AdviceLockTimeout},
	{"sqlite", "sqlite3.OperationalError", "database is locked", AdviceLockTimeout},
	{"oracle", "java.sql.SQLException", "ORA-00054: resource busy and acquire with NOWAIT specified or timeout expired", AdviceLockTimeout},

	// Deadlocks.
	{"postgresql", "org.postgresql.util.PSQLException", "ERROR: deadlock detected", AdviceDeadlock},
	{"mysql", "mysql.connector.errors.InternalError", "1213 (40001): Deadlock found when trying to get lock; try restarting transaction", AdviceDeadlock},
	{"sqlserver", "SqlException", "Transaction (Process ID 52) was deadlocked on lock resources with another process", AdviceDeadlock},
	{"go", "", "fatal error: all goroutines are asleep - deadlock!", AdviceDeadlock},

	// Two transactions changed the same data; the loser must be run again.
	{"postgresql", "psycopg.errors.SerializationFailure", "could not serialize access due to concurrent update", AdviceWriteConflict},
	{"cockroachdb", "", "restart transaction: TransactionRetryWithProtoRefreshError: WriteTooOldError", AdviceWriteConflict},
	{"mongodb", "MongoServerError", "WriteConflict error: this operation conflicted with another operation. Please retry your operation or multi-document transaction.", AdviceWriteConflict},
	{"java", "org.hibernate.StaleObjectStateException", "Row was updated or deleted by another transaction", AdviceWriteConflict},
	{"java", "org.springframework.orm.ObjectOptimisticLockingFailureException", "Batch update returned unexpected row count", AdviceWriteConflict},
	{"dotnet", "Microsoft.EntityFrameworkCore.DbUpdateConcurrencyException", "The database operation was expected to affect 1 row(s), but actually affected 0 row(s)", AdviceWriteConflict},

	// A write sent to a replica, usually just after a failover.
	{"postgresql", "psycopg.errors.ReadOnlySqlTransaction", "cannot execute INSERT in a read-only transaction", AdviceReadOnlyStore},
	{"redis", "redis.exceptions.ReadOnlyError", "You can't write against a read only replica.", AdviceReadOnlyStore},
	{"mysql", "", "The MySQL server is running with the --read-only option so it cannot execute this statement", AdviceReadOnlyStore},
	{"mongodb", "MongoServerError", "NotWritablePrimary: not primary", AdviceReadOnlyStore},

	// Connections run out.
	{"postgresql", "", "FATAL: remaining connection slots are reserved for non-replication superuser connections", AdviceConnectionsFull},
	{"java", "java.sql.SQLTransientConnectionException", "HikariPool-1 - Connection is not available, request timed out after 30000ms.", AdviceConnectionsFull},
	{"python", "sqlalchemy.exc.TimeoutError", "QueuePool limit of size 5 overflow 10 reached, connection timed out, timeout 30.00", AdviceConnectionsFull},
	{"mysql", "", "Error 1040: Too many connections", AdviceConnectionsFull},
	{"dotnet", "System.InvalidOperationException", "Timeout expired. The timeout period elapsed prior to obtaining a connection from the pool.", AdviceConnectionsFull},
	{"node", "PrismaClientKnownRequestError", "Timed out fetching a new connection from the connection pool.", AdviceConnectionsFull},

	// The database's other answers.
	{"postgresql", "psycopg.errors.UniqueViolation", `duplicate key value violates unique constraint "users_email_key"`, AdviceDuplicateKey},
	{"mysql", "", "Error 1062: Duplicate entry 'a@b.c' for key 'users.email'", AdviceDuplicateKey},
	{"mongodb", "MongoServerError", "E11000 duplicate key error collection: shop.users index: email_1 dup key", AdviceDuplicateKey},
	{"postgresql", "psycopg.errors.UndefinedColumn", `column "discount" does not exist`, AdviceSchemaMismatch},
	{"postgresql", "org.postgresql.util.PSQLException", `ERROR: relation "coupons" does not exist`, AdviceSchemaMismatch},
	{"mysql", "", "Error 1054: Unknown column 'discount' in 'field list'", AdviceSchemaMismatch},
	{"mysql", "", "Error 1146: Table 'shop.coupons' doesn't exist", AdviceSchemaMismatch},
	{"redis", "ReplyError", "WRONGTYPE Operation against a key holding the wrong kind of value", AdviceCacheWrongType},

	// Refused credentials.
	{"postgresql", "", `FATAL: password authentication failed for user "shop"`, AdviceAuthFailed},
	{"mysql", "", "Error 1045: Access denied for user 'shop'@'10.0.0.3' (using password: YES)", AdviceAuthFailed},
	{"redis", "", "NOAUTH Authentication required.", AdviceAuthFailed},
	{"grpc", "", "7 PERMISSION_DENIED: permission denied", AdviceAuthFailed},

	// Disk and file descriptors.
	{"go", "*fs.PathError", "write /data/orders.log: no space left on device", AdviceDiskFull},
	{"node", "Error", "ENOSPC: no space left on device, write", AdviceDiskFull},
	{"python", "OSError", "[Errno 28] No space left on device", AdviceDiskFull},
	{"postgresql", "", `could not extend file "base/16384/2619": No space left on device`, AdviceDiskFull},
	{"dotnet", "System.IO.IOException", "There is not enough space on the disk.", AdviceDiskFull},
	{"linux", "", "Disk quota exceeded", AdviceDiskFull},
	{"go", "", "accept tcp [::]:8080: accept4: too many open files", AdviceTooManyFiles},
	{"node", "Error", "EMFILE: too many open files, open '/app/tmp/1'", AdviceTooManyFiles},
	{"java", "java.net.SocketException", "Too many open files", AdviceTooManyFiles},

	// Turned away on purpose: by the other side, or by this side's breaker.
	{"python", "openai.RateLimitError", "Error code: 429 - Rate limit reached for requests", AdviceRateLimited},
	{"aws", "ThrottlingException", "Rate exceeded", AdviceRateLimited},
	{"grpc", "", "8 RESOURCE_EXHAUSTED: Quota exceeded for quota metric", AdviceRateLimited},
	{"java", "org.springframework.web.client.HttpClientErrorException$TooManyRequests", "429 Too Many Requests", AdviceRateLimited},
	{"java", "io.github.resilience4j.circuitbreaker.CallNotPermittedException", "CircuitBreaker 'payments' is OPEN and does not permit further calls", AdviceCircuitOpen},
	{"dotnet", "Polly.CircuitBreaker.BrokenCircuitException", "The circuit is now open and is not allowing calls.", AdviceCircuitOpen},
	{"go", "", "circuit breaker is open", AdviceCircuitOpen},
	{"node", "Error", "Breaker is open", AdviceCircuitOpen},

	// Memory, stack, threads.
	{"java", "java.lang.OutOfMemoryError", "Java heap space", AdviceOutOfMemory},
	{"python", "MemoryError", "", AdviceOutOfMemory},
	{"node", "", "FATAL ERROR: Reached heap limit Allocation failed - JavaScript heap out of memory", AdviceOutOfMemory},
	{"php", "Error", "Allowed memory size of 134217728 bytes exhausted (tried to allocate 20480 bytes)", AdviceOutOfMemory},
	{"java", "java.lang.StackOverflowError", "", AdviceStackOverflow},
	{"python", "RecursionError", "maximum recursion depth exceeded while calling a Python object", AdviceStackOverflow},
	{"node", "RangeError", "Maximum call stack size exceeded", AdviceStackOverflow},
	{"ruby", "SystemStackError", "stack level too deep", AdviceStackOverflow},
	{"go", "", "runtime: goroutine stack exceeds 1000000000-byte limit", AdviceStackOverflow},
	{"java", "java.lang.OutOfMemoryError", "unable to create native thread: possibly out of memory or process/resource limits reached", AdviceThreadsExhausted},
	{"python", "RuntimeError", "can't start new thread", AdviceThreadsExhausted},
	{"java", "java.util.concurrent.RejectedExecutionException", "Task rejected from java.util.concurrent.ThreadPoolExecutor[Running, pool size = 8, active threads = 8, queued tasks = 100]", AdviceThreadsExhausted},

	// Shared data changed by two threads at once.
	{"go", "", "fatal error: concurrent map writes", AdviceConcurrentAccess},
	{"go", "", "fatal error: concurrent map iteration and map write", AdviceConcurrentAccess},
	{"java", "java.util.ConcurrentModificationException", "", AdviceConcurrentAccess},
	{"python", "RuntimeError", "dictionary changed size during iteration", AdviceConcurrentAccess},
	{"dotnet", "System.InvalidOperationException", "Collection was modified; enumeration operation may not execute.", AdviceConcurrentAccess},

	// A build shipped without something it needs.
	{"python", "ModuleNotFoundError", "No module named 'stripe'", AdviceMissingDependency},
	{"node", "Error", "Cannot find module 'stripe'", AdviceMissingDependency},
	{"java", "java.lang.NoClassDefFoundError", "com/fasterxml/jackson/databind/ObjectMapper", AdviceMissingDependency},
	{"java", "java.lang.NoSuchMethodError", "'void com.google.common.base.Preconditions.checkArgument(boolean)'", AdviceMissingDependency},
	{"dotnet", "System.IO.FileNotFoundException", "Could not load file or assembly 'Newtonsoft.Json, Version=13.0.0.0'", AdviceMissingDependency},
	{"linux", "", "error while loading shared libraries: libpq.so.5: cannot open shared object file", AdviceMissingDependency},

	// Bugs in the code.
	{"go", "", "runtime error: invalid memory address or nil pointer dereference", AdviceNullReference},
	{"python", "AttributeError", "'NoneType' object has no attribute 'id'", AdviceNullReference},
	{"dotnet", "System.NullReferenceException", "Object reference not set to an instance of an object.", AdviceNullReference},
	{"go", "", "runtime error: index out of range [3] with length 3", AdviceMissingKey},
	{"go", "", "runtime error: integer divide by zero", AdviceDivisionByZero},
	{"java", "java.lang.ArithmeticException", "/ by zero", AdviceDivisionByZero},
	{"java", "java.lang.NumberFormatException", `For input string: "12a"`, AdviceBadInput},

	// False positives: a word of a kind, and not that kind.
	{"any", "OrderError", "the order was rejected by the warehouse", AdviceUnknown},
	{"any", "", "certificate number 12 was issued to the customer", AdviceUnknown},
	{"any", "", "customer changed the delivery address during checkout", AdviceUnknown},
	{"any", "", "loan interest rate exceeded the legal maximum", AdviceUnknown},
	{"any", "", "disk usage report was generated", AdviceUnknown},
	{"any", "", "account is locked by an administrator", AdviceUnknown},
	{"any", "", "module 3 of the course is not finished", AdviceUnknown},
	{"any", "", "the document is read-only for this role", AdviceUnknown},
	{"any", "", "coupon threads were merged", AdviceUnknown},
	{"java", "java.io.FileNotFoundException", "/etc/shop/prices.csv (No such file or directory)", AdviceUnknown},
	{"any", "PageNotFoundError", "no page 7", AdviceUnknown},
	{"any", "", "payment provider declined the card", AdviceUnknown},
}

func TestFailureMessagesOfEveryRuntimeAreRecognised(t *testing.T) {
	if len(failureMessages) < 100 {
		t.Fatalf("the scenario table has %d rows, want at least 100", len(failureMessages))
	}
	right, named, wrong := 0, 0, 0
	for _, c := range failureMessages {
		got := AdviceFor(c.exception, c.message)
		if got == c.want {
			right++
			continue
		}
		if got == AdviceUnknown {
			named++
		} else {
			wrong++
		}
		t.Errorf("%s: %s %q = %s, want %s", c.runtime, c.exception, c.message, got, c.want)
	}
	t.Logf("%d scenarios: %d right, %d not recognised, %d named as something else", len(failureMessages), right, named, wrong)
}

// "enotfound" inside a class name is not a name that did not resolve.
func TestAFileThatIsNotThereIsNotADNSFailure(t *testing.T) {
	for _, exception := range []string{"java.io.FileNotFoundException", "ModuleNotFoundError"} {
		if got := PlainFailure(exception, "prices", "", ""); got != nil {
			t.Errorf("%s is said as %s", exception, got.Key)
		}
	}
	if got := PlainFailure("java.net.UnknownHostException", "orders", "", "orders:80"); got == nil || got.Key != "say.failure.not_found" {
		t.Errorf("an unknown host is said as %v", got)
	}
}
