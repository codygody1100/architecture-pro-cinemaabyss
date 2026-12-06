const newman = require('newman');
const fs = require('fs');
const path = require('path');
const dns = require('dns');
const net = require('net');
const http = require('http');
const https = require('https');
const yargs = require('yargs/yargs');
const { hideBin } = require('yargs/helpers');

// Parse command line arguments
const argv = yargs(hideBin(process.argv))
  .option('environment', {
    alias: 'e',
    description: 'Environment to run tests against',
    type: 'string',
    default: 'local'
  })
  .option('collection', {
    alias: 'c',
    description: 'Collection to run',
    type: 'string',
    default: 'CinemaAbyss'
  })
  .option('folder', {
    alias: 'f',
    description: 'Specific folder in the collection to run',
    type: 'string'
  })
  .option('reporters', {
    alias: 'r',
    description: 'Reporters to use (comma-separated)',
    type: 'string',
    default: 'cli,htmlextra,junit'
  })
  .option('bail', {
    alias: 'b',
    description: 'Stop on first error',
    type: 'boolean',
    default: false
  })
  .option('timeout', {
    alias: 't',
    description: 'Request timeout in ms',
    type: 'number',
    default: 10000
  })
  .option('ssl-extra-ca-certs', {
    description: 'PEM CA certificate for a local HTTPS environment',
    type: 'string'
  })
  .option('resolve', {
    description: 'Resolve one hostname locally, e.g. cinemaabyss.example.com=127.0.0.1',
    type: 'string'
  })
  .help()
  .alias('help', 'h')
  .argv;

// Create reports directory if it doesn't exist
const reportsDir = path.join(__dirname, 'reports');
if (!fs.existsSync(reportsDir)) {
  fs.mkdirSync(reportsDir, { recursive: true });
}

// Configure Newman run
const collectionPath = path.join(__dirname, `${argv.collection}.postman_collection.json`);
const environmentPath = path.join(__dirname, `${argv.environment}.environment.json`);

// Validate files exist
if (!fs.existsSync(collectionPath)) {
  console.error(`Collection file not found: ${collectionPath}`);
  process.exit(1);
}

if (!fs.existsSync(environmentPath)) {
  console.error(`Environment file not found: ${environmentPath}`);
  process.exit(1);
}

// Parse reporters
const reporters = argv.reporters.split(',').map(r => r.trim());

// Configure Newman options
const newmanOptions = {
  collection: require(collectionPath),
  environment: require(environmentPath),
  reporters: reporters,
  reporter: {
    htmlextra: {
      export: path.join(reportsDir, `report-${argv.environment}-${new Date().toISOString().replace(/:/g, '-')}.html`),
      showOnlyFails: false,
      noSyntaxHighlighting: false,
      testPaging: true,
      browserTitle: "CinemaAbyss API Test Report",
      title: "CinemaAbyss API Test Report",
      titleSize: 1,
      omitHeaders: false
    },
    junit: {
      export: path.join(reportsDir, `junit-report-${argv.environment}-${new Date().toISOString().replace(/:/g, '-')}.xml`)
    }
  },
  bail: argv.bail,
  timeoutRequest: argv.timeout,
  sslExtraCaCerts: argv.sslExtraCaCerts,
  delayRequest: 100 // Small delay between requests
};

// An optional per-run DNS mapping avoids changing the machine's hosts file.
// Host/SNI remain the real domain and TLS certificate verification stays enabled.
if (argv.resolve) {
  const [hostname, address, extra] = argv.resolve.split('=');
  const family = net.isIP(address || '');
  if (!hostname || !family || extra !== undefined) {
    console.error('--resolve must be hostname=IP');
    process.exit(1);
  }
  const lookup = (name, options, callback) => {
    if (typeof options === 'function') { callback = options; options = {}; }
    if (name !== hostname) { return dns.lookup(name, options, callback); }
    if (options && options.all) { callback(null, [{ address, family }]); }
    else { callback(null, address, family); }
  };
  newmanOptions.requestAgents = {
    http: new http.Agent({ lookup }),
    https: new https.Agent({ lookup })
  };
}

// Add folder option if specified
if (argv.folder) {
  newmanOptions.folder = argv.folder;
}

// Run Newman
console.log(`Running tests against ${argv.environment} environment...`);
newman.run(newmanOptions, function (err, summary) {
  if (err) { 
    console.error('Error running Newman:', err);
    process.exit(1);
  }
  
  // Log results
  console.log('Newman run completed!');
  
  const failureCount = summary.run.failures.length;
  console.log(`Total requests: ${summary.run.stats.requests.total}`);
  console.log(`Failed requests: ${summary.run.stats.requests.failed}`);
  console.log(`Total assertions: ${summary.run.stats.assertions.total}`);
  console.log(`Failed assertions: ${summary.run.stats.assertions.failed}`);
  
  // Exit with appropriate code
  process.exit(failureCount > 0 ? 1 : 0);
});
